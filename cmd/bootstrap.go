package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/hub"
	"github.com/samhvw8/harness-ordo/internal/profile"
	"github.com/samhvw8/harness-ordo/internal/source"
)

var bootstrapPush bool

var bootstrapCmd = &cobra.Command{
	Use:   "bootstrap",
	Short: "Set up hordo on a new machine: sync sources and fix profiles",
	Long: `Without flags: sync sources from hordo.toml, then fix all profiles. Run it after
your dotfiles land on a new machine (chezmoi apply, mise dotfiles, stow, ...).

With --push (chezmoi only): add local-only hub items, hordo.toml and profiles to
chezmoi. Not needed when ~/.hordo is already linked from a dotfiles repo — commit
there instead.

New machine:   <restore dotfiles> && hordo bootstrap
After changes: hordo bootstrap --push   # chezmoi users`,
	RunE: runBootstrap,
}

func init() {
	rootCmd.AddCommand(bootstrapCmd)
	bootstrapCmd.Flags().BoolVar(&bootstrapPush, "push", false, "chezmoi only: add local-only hub items to chezmoi (skip source-installed)")
}

func runBootstrap(cmd *cobra.Command, args []string) error {
	if bootstrapPush {
		return runBootstrapPush()
	}
	return runBootstrapPull()
}

func runBootstrapPull() error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}

	// Step 1: source sync
	fmt.Println("=== Syncing sources ===")
	if err := runSourceSync(); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: source sync had errors: %v\n", err)
	}

	// Step 2: profile fix --all --force
	fmt.Println("=== Fixing profiles ===")
	mgr := profile.NewManager(paths)
	profiles, err := mgr.List()
	if err != nil {
		return fmt.Errorf("failed to list profiles: %w", err)
	}

	fixForce = true
	for _, p := range profiles {
		fmt.Printf("Fixing profile: %s\n", p.Name)
		if err := fixProfile(paths, p); err != nil {
			fmt.Fprintf(os.Stderr, "  Warning: %v\n", err)
		}
	}

	// Step 3: omp, only when the user has actually opted in on this machine.
	// Opt-in is "ccp owns something in omp": writing AGENTS.md into a harness the
	// user never linked would silently push the profile into every omp session.
	if agentDir := profile.OmpAgentDir(); agentDir != "" {
		if _, err := os.Stat(agentDir); err == nil {
			optedIn, err := profile.OmpOptedIn(paths)
			switch {
			case err != nil:
				fmt.Fprintf(os.Stderr, "  Warning: %v\n", err)
			case !optedIn:
				fmt.Println("=== omp ===")
				fmt.Println("  omp is installed but hordo has not linked anything here; run 'hordo omp sync' to mirror a profile")
			default:
				active, err := mgr.GetActive()
				if err != nil {
					fmt.Fprintf(os.Stderr, "  Warning: %v\n", err)
				} else if active == nil {
					fmt.Println("  No active profile; nothing to mirror")
				} else if result, err := profile.OmpSync(paths, active); err != nil {
					fmt.Fprintf(os.Stderr, "  Warning: %v\n", err)
				} else {
					fmt.Printf("=== Syncing omp ===\n  Mirrored profile '%s': %d linked, %d removed, %d notes\n",
						active.Name, len(result.Linked), len(result.Removed), len(result.Notes))
				}
			}
		}
	}

	// Step 4: opencode, agy and pi, each only once the user has synced it here
	if active, err := mgr.GetActive(); err == nil && active != nil {
		followHarnesses(paths, active.Name)
	}

	fmt.Println("\nBootstrap complete.")
	return nil
}

func runBootstrapPush() error {
	if _, err := exec.LookPath("chezmoi"); err != nil {
		return fmt.Errorf("--push adds files to chezmoi, which is not in PATH; if ~/.hordo is linked from another dotfiles repo, commit the changes there instead")
	}
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}

	// Build set of source-installed items ("skills/name", "agents/name.md")
	sourceItems := make(map[string]bool)
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err == nil {
		for _, entry := range registry.ListSources() {
			for _, item := range entry.Source.Installed {
				sourceItems[item] = true
			}
		}
	}

	// Scan hub for all items
	scanner := hub.NewScanner()
	h, err := scanner.Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}

	// Collect local-only item paths
	var addPaths []string
	for _, item := range h.AllItems() {
		key := string(item.Type) + "/" + item.Name
		if sourceItems[key] {
			continue
		}
		addPaths = append(addPaths, item.Path)
	}

	// Also add bundles (check if source-installed)
	for _, b := range h.Bundles {
		key := "bundles/" + b.Name
		if sourceItems[key] {
			continue
		}
		addPaths = append(addPaths, paths.BundleDir(b.Name))
	}

	// Always add hordo.toml (with its hordo.lock, when there is one) and profiles
	cfgPath := filepath.Join(paths.HordoDir, "hordo.toml")
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		if _, err := os.Stat(filepath.Join(paths.HordoDir, "ccp.toml")); err == nil {
			cfgPath = filepath.Join(paths.HordoDir, "ccp.toml")
		}
	}
	addPaths = append(addPaths, cfgPath)
	lockPath := config.HordoLockPath(paths.HordoDir)
	if _, err := os.Stat(lockPath); err == nil {
		addPaths = append(addPaths, lockPath)
	}
	profileDirs, _ := os.ReadDir(paths.ProfilesDir)
	for _, d := range profileDirs {
		if !d.IsDir() || d.Name() == "shared" {
			continue
		}
		pDir := filepath.Join(paths.ProfilesDir, d.Name())
		// Add profile.toml and settings files, not runtime data
		for _, name := range []string{"profile.toml", "settings.json", "settings-fragment.json", "CLAUDE.md"} {
			p := filepath.Join(pDir, name)
			if _, err := os.Stat(p); err == nil {
				addPaths = append(addPaths, p)
			}
		}
	}

	if len(addPaths) == 0 {
		fmt.Println("Nothing to add to chezmoi.")
		return nil
	}

	fmt.Printf("Adding %d local items to chezmoi (%d source items skipped)...\n", len(addPaths), len(sourceItems))

	// chezmoi add in batches to avoid arg limits
	batchSize := 50
	for i := 0; i < len(addPaths); i += batchSize {
		end := min(i+batchSize, len(addPaths))
		batch := addPaths[i:end]
		args := append([]string{"add"}, batch...)
		cmd := exec.Command("chezmoi", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("chezmoi add failed: %w", err)
		}
	}

	// Show summary
	var types []string
	typeCounts := make(map[string]int)
	for _, p := range addPaths {
		rel, _ := filepath.Rel(paths.HubDir, p)
		parts := strings.SplitN(rel, string(filepath.Separator), 2)
		if len(parts) >= 1 && parts[0] != ".." {
			typeCounts[parts[0]]++
		}
	}
	for t, c := range typeCounts {
		types = append(types, fmt.Sprintf("%s: %d", t, c))
	}
	fmt.Printf("Done. %s\n", strings.Join(types, ", "))

	return nil
}
