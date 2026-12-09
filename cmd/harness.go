package cmd

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var harnessListJSON bool

var harnessCmd = &cobra.Command{
	Annotations: map[string]string{harnessAnnotation: "true"},
	Use:         "harness",
	Short:       "Manage custom harness plugins (TOML manifests and executable plugins)",
	Hidden:      true,
	Long: `Mirror a ccp profile into custom harnesses using declarative TOML manifests
(~/.ccp/harnesses/<id>.toml) or executable stdin/stdout JSON plugins
(~/.ccp/harnesses/<id> or ccp-harness-<id> on PATH).

Both plugin kinds produce a declarative sync plan; ccp validates every path and
owns all file writes, symlinks, and hash-tracked ownership ledgers.

After the first 'ccp harness sync <id>', ccp keeps that harness current on
'ccp use -g', linking or unlinking in the active profile, hub updates, and
'ccp bootstrap'.`,
}

var harnessListCmd = &cobra.Command{
	Use:   "list",
	Short: "List discovered custom harness plugins",
	Args:  cobra.NoArgs,
	RunE:  runHarnessList,
}

var harnessSyncCmd = &cobra.Command{
	Use:   "sync <id> [profile]",
	Short: "Mirror a profile into a custom harness (default: active profile)",
	Args:  cobra.RangeArgs(1, 2),
	RunE:  runHarnessSync,
}

var harnessCheckCmd = &cobra.Command{
	Use:   "check [id] [profile]",
	Short: "Validate custom harness plugin(s) and preview their sync plan without writing",
	Args:  cobra.MaximumNArgs(2),
	RunE:  runHarnessCheck,
}

var harnessRemoveCmd = &cobra.Command{
	Use:   "remove <id>",
	Short: "Remove ccp-managed files and opt out of automatic syncing for a custom harness",
	Args:  cobra.ExactArgs(1),
	RunE:  runHarnessRemove,
}

var agyCmd = &cobra.Command{
	Annotations: map[string]string{harnessAnnotation: "true"},
	Use:         "agy",
	Short:       "Mirror a profile into Antigravity CLI (agy)",
	Hidden:      true,
	Long: `Mirror a ccp profile into Antigravity CLI (agy), whose global config is
~/.gemini/config.

agy does not read ~/.claude, so ccp sets it up from the profile:
  AGENTS.md   a link to the profile's CLAUDE.md (agy loads it always-on)
  GEMINI.md   the body of the output style the profile's outputStyle selects
  rules/      converted copies: paths becomes a glob trigger, the rest always_on
  agents/     converted copies: agy's tool names, subagent mode, flash/pro models
  skills/     links to the hub items behind the profile's skills

ccp records the files it writes and only ever replaces or removes those: a file
you wrote, or one of ccp's you edited by hand, is left alone and reported. A
rules/, agents/ or skills/ directory that is itself a symlink is not written
through.

Hooks, local commands, output-style and MCP servers go into plugins/ccp/, and
source-installed commands go into per-source plugins under plugins/<source>/,
so your own hooks.json, mcp_config.json and plugins are never touched:
  hooks       the profile's Claude Code hooks, unchanged; 'ccp hook-adapt' gives
              each one the payload it expects and turns its answer into agy's
  commands    one skill each; agy runs a skill when you type /<plugin>:<name>
  mcp.json    the profile's servers in agy's format (agy names them
              ccp_<server>), in a file only you can read
A hook your own hooks.json already runs is not ported twice, and neither is a
server your own mcp_config.json or another plugin already has.

After the first sync, ccp keeps agy current on 'ccp use -g', on linking or
unlinking in the active profile, and on 'ccp bootstrap'.`,
}

var agySyncCmd = &cobra.Command{
	Use:   "sync [profile]",
	Short: "Mirror a profile's context, rules, agents, skills, hooks, commands and output style into agy (default: active profile)",
	Args:  cobra.MaximumNArgs(1),
	RunE:  func(_ *cobra.Command, args []string) error { return runAgySync(args) },
}

var opencodeCmd = &cobra.Command{
	Annotations: map[string]string{harnessAnnotation: "true"},
	Use:         "opencode",
	Short:       "Mirror a profile into opencode",
	Hidden:      true,
	Long: `Mirror a ccp profile into opencode (~/.config/opencode).

opencode already reads ~/.claude/CLAUDE.md and ~/.claude/skills/, which follow
the active profile, and takes rules through the "instructions" list in its
opencode.json — point it at "{env:HOME}/.claude/rules/*.md". What it cannot read
is agents and commands, whose frontmatter differs from Claude Code's, so ccp
writes converted copies into opencode's agent/ and command/ directories.

opencode has no output styles. ccp writes the body of the style the profile's
outputStyle setting selects into output-style.md; add that file to the
"instructions" list once, and sync reminds you while it is missing.

ccp records the files it writes and only ever replaces or removes those: a file
you wrote, or one of ccp's you edited by hand, is left alone and reported.
Hooks are not mirrored — opencode runs hooks as plugins.

After the first sync, ccp keeps opencode current on 'ccp use -g', on linking or
unlinking in the active profile, and on 'ccp bootstrap'.`,
}

var opencodeSyncCmd = &cobra.Command{
	Use:   "sync [profile]",
	Short: "Mirror a profile's agents, commands and output style into opencode (default: active profile)",
	Args:  cobra.MaximumNArgs(1),
	RunE:  func(_ *cobra.Command, args []string) error { return runOpencodeSync(args) },
}

var piCmd = &cobra.Command{
	Annotations: map[string]string{harnessAnnotation: "true"},
	Use:         "pi",
	Short:       "Mirror a profile into pi (AGENTS.md, skills, prompts, output style)",
	Hidden:      true,
	Long: `Mirror a ccp profile into pi (~/.pi/agent, or PI_CODING_AGENT_DIR).

pi natively loads AGENTS.md, skills/, prompts/, and APPEND_SYSTEM.md from its
agent directory, and has no separate rules loader. ccp merges the profile's
CLAUDE.md and profile rules into AGENTS.md (tracked by the copy ledger,
replacing an earlier ccp-profile AGENTS.md symlink and never overwriting a
hand-written AGENTS.md), links skills and commands into skills/ and prompts/,
and writes the active output style into APPEND_SYSTEM.md.

After the first sync, ccp keeps pi current whenever the active profile changes:
'ccp use -g', link and unlink, 'profile edit', 'profile sync' and 'ccp bootstrap'.
Existing non-ccp files and hand-edited copies are left alone.`,
}

var piSyncCmd = &cobra.Command{
	Use:   "sync [profile]",
	Short: "Mirror a profile into pi (default: active profile)",
	Args:  cobra.MaximumNArgs(1),
	RunE:  func(_ *cobra.Command, args []string) error { return runPiSync(args) },
}

var piRemoveCmd = &cobra.Command{
	Use:   "remove",
	Short: "Opt out of pi and remove ccp-owned files in pi",
	Args:  cobra.NoArgs,
	RunE:  func(_ *cobra.Command, _ []string) error { return runPiRemove() },
}

var codexCmd = &cobra.Command{
	Annotations: map[string]string{harnessAnnotation: "true"},
	Use:         "codex",
	Short:       "Mirror a profile into Codex CLI (AGENTS.md, skills, prompts, agents, hooks)",
	Hidden:      true,
	Long: `Mirror a ccp profile into Codex CLI (~/.codex, or CODEX_HOME).

ccp writes into Codex's home directory without modifying ~/.codex/config.toml:
  AGENTS.md   merged CLAUDE.md, harness-filtered rules, and active output style
  skills/     links to the hub items behind the profile's skills
  prompts/    links to top-level commands/*.md
  agents/     converted standalone TOML agents (<name>.toml)
  hooks.json  portable Claude Code command hooks (trust via /hooks in codex)

mcp.json servers are injected into rendered config.toml during isolated
'ccp run -- codex' sessions. After the first sync, ccp keeps codex current
on 'ccp use -g', link/unlink, 'profile edit', 'profile sync', and 'ccp bootstrap'.`,
}

var codexSyncCmd = &cobra.Command{
	Use:   "sync [profile]",
	Short: "Mirror a profile into codex (default: active profile)",
	Args:  cobra.MaximumNArgs(1),
	RunE:  func(_ *cobra.Command, args []string) error { return runCodexSync(args) },
}

var codexStatusCmd = &cobra.Command{
	Use:     "status",
	Aliases: []string{"list"},
	Short:   "Show codex opt-in state and synced profile",
	Args:    cobra.NoArgs,
	RunE:    func(_ *cobra.Command, _ []string) error { return runCodexStatus() },
}

var codexRemoveCmd = &cobra.Command{
	Use:   "remove",
	Short: "Opt out of codex and remove ccp-owned files in codex",
	Args:  cobra.NoArgs,
	RunE:  func(_ *cobra.Command, _ []string) error { return runCodexRemove() },
}

func init() {
	harnessListCmd.Flags().BoolVarP(&harnessListJSON, "json", "j", false, "Output as JSON")
	harnessCmd.AddCommand(harnessListCmd, harnessSyncCmd, harnessCheckCmd, harnessRemoveCmd)
	agyCmd.AddCommand(agySyncCmd)
	opencodeCmd.AddCommand(opencodeSyncCmd)
	piCmd.AddCommand(piSyncCmd, piRemoveCmd)
	codexCmd.AddCommand(codexSyncCmd, codexStatusCmd, codexRemoveCmd)
	rootCmd.AddCommand(harnessCmd, agyCmd, opencodeCmd, piCmd, codexCmd)
}

func runHarnessList(cmd *cobra.Command, _ []string) error {
	cmd.SilenceUsage = true
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	plugins, err := profile.DiscoverHarnesses(paths)
	if err != nil {
		return err
	}
	if harnessListJSON {
		type itemJSON struct {
			ID      string `json:"id"`
			Name    string `json:"name,omitempty"`
			Kind    string `json:"kind"`
			Builtin bool   `json:"builtin"`
			Path    string `json:"path"`
			Root    string `json:"root,omitempty"`
			OptedIn bool   `json:"opted_in"`
			Error   string `json:"error,omitempty"`
		}
		out := make([]itemJSON, len(plugins))
		for i, p := range plugins {
			j := itemJSON{ID: p.ID, Name: p.Name, Kind: p.Kind, Builtin: p.Builtin, Path: p.Path, Root: p.Root, OptedIn: p.OptedIn}
			if p.Err != nil {
				j.Error = p.Err.Error()
			}
			out[i] = j
		}
		return encodeJSONStdout(out)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  ID\tKIND\tOPTED IN\tROOT\tPATH")
	for _, p := range plugins {
		opted := "no"
		if p.OptedIn {
			opted = "yes"
		}
		root := p.Root
		if root == "" {
			root = "-"
		}
		if p.Err != nil {
			root = "ERROR: " + p.Err.Error()
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\n", p.ID, p.Kind, opted, root, p.Path)
	}
	w.Flush()
	return nil
}

func resolveHarnessTargetProfile(paths *config.Paths, profileName string) (*profile.Profile, error) {
	var args []string
	if profileName != "" {
		args = []string{profileName}
	}
	return resolveTargetProfile(profile.NewManager(paths), args)
}

func resolveOptionalProfile(args []string) (*config.Paths, *profile.Profile, error) {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return nil, nil, err
	}
	p, err := resolveTargetProfile(mgr, args)
	return paths, p, err
}

func runHarnessSync(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	profileName := ""
	if len(args) == 2 {
		profileName = args[1]
	}
	p, err := resolveHarnessTargetProfile(paths, profileName)
	if err != nil {
		return err
	}
	result, err := profile.HarnessSync(paths, args[0], p)
	if err != nil {
		return err
	}
	fmt.Printf("Mirrored profile '%s' into %s (%s)\n", p.Name, result.Root, args[0])
	warnInactiveCarrier(paths, p)
	reportHarnessResult(result, true)
	return nil
}

func runHarnessCheck(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	var plugins []profile.HarnessPlugin
	profileName := ""
	failed := 0
	if len(args) >= 1 {
		all, err := profile.DiscoverHarnesses(paths)
		if err != nil {
			return err
		}
		for _, pl := range all {
			if pl.ID != args[0] {
				continue
			}
			if pl.Err != nil {
				fmt.Printf("%s: FAIL — %v\n", pl.ID, pl.Err)
				failed++
				continue
			}
			plugins = append(plugins, pl)
		}
		if len(plugins) == 0 && failed == 0 {
			if _, fErr := profile.FindHarness(paths, args[0]); fErr != nil {
				fmt.Printf("%s: FAIL — %v\n", args[0], fErr)
				return fmt.Errorf("1 harness plugin(s) failed check")
			}
		}
		if len(args) == 2 {
			profileName = args[1]
		}
	} else {
		if plugins, err = profile.DiscoverHarnesses(paths); err != nil {
			return err
		}
	}
	var p *profile.Profile
	if len(plugins) > 0 {
		if p, err = resolveHarnessTargetProfile(paths, profileName); err != nil {
			return err
		}
	}

	for _, pl := range plugins {
		if pl.Err != nil {
			fmt.Printf("%s: FAIL — %v\n", pl.ID, pl.Err)
			failed++
			continue
		}
		plan, err := profile.HarnessBuildPlan(paths, pl, p)
		if err != nil {
			fmt.Printf("%s: FAIL — %v\n", pl.ID, err)
			failed++
			continue
		}
		styleNote := ""
		if plan.StyleFile != "" {
			styleNote = ", style=" + plan.StyleFile
		}
		fmt.Printf("%s: OK — root=%s (%d links, %d copies%s)\n",
			pl.ID, plan.Root, len(plan.Links), len(plan.Copies), styleNote)
		for _, s := range plan.Skipped {
			fmt.Printf("  skipped: %s\n", s)
		}
		for _, n := range plan.Notes {
			fmt.Printf("  note: %s\n", n)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d harness plugin(s) failed check", failed)
	}
	return nil
}

func runHarnessRemove(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	result, err := profile.HarnessRemove(paths, args[0])
	if err != nil {
		return err
	}
	fmt.Printf("Opted out of custom harness '%s'\n", args[0])
	reportHarnessResult(result, false)
	return nil
}

func runAgySync(args []string) error {
	paths, p, err := resolveOptionalProfile(args)
	if err != nil {
		return err
	}
	result, err := profile.AgySync(paths, p)
	if err != nil {
		return err
	}
	fmt.Printf("Mirrored profile '%s' into %s\n", p.Name, profile.AgyConfigDir())
	warnInactiveCarrier(paths, p)
	reportAgyResult(result, true)
	return nil
}

func runOpencodeSync(args []string) error {
	paths, p, err := resolveOptionalProfile(args)
	if err != nil {
		return err
	}
	result, err := profile.OpencodeSync(paths, p)
	if err != nil {
		return err
	}
	fmt.Printf("Mirrored profile '%s' into %s\n", p.Name, profile.OpencodeConfigDir())
	warnInactiveCarrier(paths, p)
	reportOpencodeResult(result, true)
	return nil
}

func runPiSync(args []string) error {
	paths, p, err := resolveOptionalProfile(args)
	if err != nil {
		return err
	}
	result, err := profile.PiSync(paths, p)
	if err != nil {
		return err
	}
	fmt.Printf("Mirrored profile '%s' into %s\n", p.Name, result.Root)
	warnInactiveCarrier(paths, p)
	reportHarnessResult(result, true)
	return nil
}

func runPiRemove() error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	result, err := profile.PiRemove(paths)
	if err != nil {
		return err
	}
	fmt.Println("Opted out of pi")
	reportHarnessResult(result, false)
	return nil
}

func runCodexSync(args []string) error {
	paths, p, err := resolveOptionalProfile(args)
	if err != nil {
		return err
	}
	result, err := profile.CodexSync(paths, p)
	if err != nil {
		return err
	}
	fmt.Printf("Mirrored profile '%s' into %s\n", p.Name, profile.CodexHomeDir())
	reportCodexResult(result, true)
	return nil
}

func runCodexStatus() error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	dir := profile.CodexHomeDir()
	if !profile.CodexOptedIn(paths) {
		fmt.Printf("codex: not opted in (root: %s)\n", dir)
		return nil
	}
	fmt.Printf("codex: opted in (profile: %s, root: %s)\n", profile.CodexSyncedProfile(paths), dir)
	return nil
}

func runCodexRemove() error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	result, err := profile.CodexRemove(paths)
	if err != nil {
		return err
	}
	fmt.Println("Opted out of codex")
	reportCodexResult(result, false)
	return nil
}

func reportCodexResult(r profile.CodexResult, verbose bool) {
	reportSyncBase(r.Written, r.Linked, r.Removed, r.Edited, r.Occupied, r.Skipped, r.Notes, "made")
	if verbose {
		if len(r.Written)+len(r.Linked)+len(r.Removed) == 0 {
			fmt.Println("  already up to date")
		}
		reportLine("hooks not ported", r.Hooks)
		reportLine("MCP notes", r.MCP)
	}
}

func followCodex(paths *config.Paths, profileName string) {
	if !profile.CodexOptedIn(paths) {
		return
	}
	active := harnessProfile(paths, profileName)
	if active == nil {
		return
	}
	result, _, err := profile.CodexFollowProfile(paths, active)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not sync codex: %v\n", err)
		return
	}
	if len(result.Written)+len(result.Linked)+len(result.Removed)+len(result.Edited)+len(result.Occupied)+
		len(result.Skipped)+len(result.Notes) > 0 {
		fmt.Println("codex:")
		reportCodexResult(result, false)
	}
}

func reportLine(label string, items []string) {
	if len(items) > 0 {
		fmt.Printf("  %s: %s\n", label, strings.Join(items, ", "))
	}
}

func reportSyncBase(written, linked, removed, edited, occupied, skipped, styleNotes []string, occupiedVerb string) {
	reportLine("written", written)
	reportLine("linked", linked)
	reportLine("removed", removed)
	reportLine("left alone (edited by hand since ccp wrote it)", edited)
	reportLine("left alone (not "+occupiedVerb+" by ccp — remove it to let ccp manage it)", occupied)
	reportLine("skipped", skipped)
	for _, s := range styleNotes {
		fmt.Printf("  %s\n", s)
	}
}

func reportHarnessResult(r profile.HarnessResult, verbose bool) {
	reportSyncBase(r.Written, r.Linked, r.Removed, r.Edited, r.Occupied, r.Skipped, append(r.Notes, r.Style...), "made")
	if verbose && !r.HasChanges() {
		fmt.Println("  already up to date")
	}
}

func reportAgyResult(r profile.AgyResult, verbose bool) {
	reportSyncBase(r.Written, r.Linked, r.Removed, r.Edited, r.Occupied, r.Skipped, append(r.Notes, r.Style...), "made")
	if verbose {
		if len(r.Written)+len(r.Linked)+len(r.Removed)+len(r.Style) == 0 {
			fmt.Println("  already up to date")
		}
		reportLine("hooks not ported", r.Hooks)
		reportLine("commands not ported", r.Commands)
		reportLine("MCP servers not ported", r.MCP)
	}
}

func reportOpencodeResult(r profile.OpencodeResult, verbose bool) {
	reportSyncBase(r.Written, nil, r.Removed, r.Edited, r.Occupied, r.Skipped, r.Style, "written")
	if r.Instructions != "" {
		fmt.Printf("  to load the output style, add %q to \"instructions\" in opencode.json\n", r.Instructions)
	}
	if verbose {
		if len(r.Written)+len(r.Removed)+len(r.Style) == 0 {
			fmt.Println("  already up to date")
		}
		if len(r.Hooks) > 0 {
			fmt.Printf("  not mirrored: hooks (%s) — opencode runs hooks as plugins\n", strings.Join(r.Hooks, ", "))
		}
	}
}

// agyProfileMismatch says, for an agy run on profileName, that agy will load
// another profile's skills, rules and agents: agy reads them only from its
// shared config, which holds the profile ccp last synced there. It is "" when
// they match or ccp has no record of a sync.
func agyProfileMismatch(paths *config.Paths, profileName string) string {
	synced := profile.AgySyncedProfile(paths)
	if synced == "" || synced == profileName {
		return ""
	}
	return fmt.Sprintf("ccp: agy loads skills, rules and agents from %s, which holds profile %s, not %s; "+
		"run 'ccp agy sync %s' to switch it (every agy session sees the change)",
		profile.AgyConfigDir(), synced, profileName, profileName)
}

func warnAgyProfileMismatch(paths *config.Paths, profileName string) {
	if msg := agyProfileMismatch(paths, profileName); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
	}
}

func followAgy(paths *config.Paths, profileName string) {
	if !profile.AgyOptedIn(paths) {
		return
	}
	active := harnessProfile(paths, profileName)
	if active == nil {
		return
	}
	result, _, err := profile.AgyFollowProfile(paths, active)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not sync agy: %v\n", err)
		return
	}
	if len(result.Written)+len(result.Linked)+len(result.Removed)+len(result.Edited)+len(result.Occupied)+
		len(result.Skipped)+len(result.Notes)+len(result.Style) > 0 {
		fmt.Println("agy:")
		reportAgyResult(result, false)
	}
}

func followOpencode(paths *config.Paths, profileName string) {
	if !profile.OpencodeOptedIn(paths) {
		return
	}
	active := harnessProfile(paths, profileName)
	if active == nil {
		return
	}
	result, _, err := profile.OpencodeFollowProfile(paths, active)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not sync opencode: %v\n", err)
		return
	}
	if len(result.Written)+len(result.Removed)+len(result.Edited)+len(result.Occupied)+len(result.Skipped)+len(result.Style) > 0 {
		fmt.Println("opencode:")
		reportOpencodeResult(result, false)
	}
}

func followCustomHarnessesExcept(paths *config.Paths, profileName string, skip []string) {
	active := harnessProfile(paths, profileName)
	if active == nil {
		return
	}
	for _, res := range profile.HarnessFollowExcept(paths, active, skip) {
		if res.Err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not sync harness %s: %v\n", res.ID, res.Err)
			continue
		}
		if res.Result.HasChanges() {
			fmt.Printf("%s:\n", res.ID)
			reportHarnessResult(res.Result, false)
		}
	}
}
