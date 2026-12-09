---
name: ccp-dev
description: "Develop, debug, and extend ccp (Claude Code Profile Manager CLI). Use when modifying Cobra commands, harness isolation/renders, caching, profile/hub/source logic, settings generation, pickers, migrations, symlinks, or tests in Go. For using ccp as a CLI user, use the `ccp` skill."
---

# ccp Development

Go CLI (`github.com/samhvw8/claude-code-profile`) for managing Claude Code and multi-harness profiles through a central hub.

## Architecture

```text
cmd/                    # Feature-grouped Cobra commands; keep thin and delegate to internal/
└── ccp/                # Binary entry point (go build -o ccp ./cmd/ccp)
internal/
├── accountusage/       # OAuth usage/profile polling & --account auto selection
├── config/             # Path resolution, CcpConfig (ccp.toml), CcpLock (ccp.lock), hook JSON types
├── hookadapt/          # Cross-harness hook translation (agy payload and answer adaptation)
├── hub/                # Hub scanning, item management, settings templates, bundles, item validation
├── migration/          # Init, reset, legacy migrations (legacy_migrator.go), keychain cache
├── picker/             # Unified Bubble Tea TUI (Model, SingleModel, TabbedModel in picker.go; fuzzy.go)
├── profile/            # Profile CRUD, manifests, settings, drift, harness sync, per-session renders
├── source/             # Source system (Registry -> Provider -> Installer, shadow links, ccp.toml)
└── symlink/            # Platform-specific symlink operations (unix/windows build tags)
```

## Patterns

### Adding or Updating Commands
1. Group commands by feature in `cmd/<command>.go` (split large helpers into `cmd/<area>_ops.go`, `cmd/helpers.go`, or `cmd/envfile.go` rather than one file per subcommand).
2. Keep `cmd/` thin: validate flags/args, call `internal/`, and format output.
3. Update `TestCLIFlagContracts` in `cmd/doctor_contract_test.go` whenever adding, renaming, or removing top-level commands, aliases, or key flags (`ccp run` uses `DisableFlagParsing: true` + `parseRunArgs` in `cmd/run.go`).
4. Respect the **7-concept budget** (6 in use): prefer flags on existing commands over adding new top-level commands.

### Profile Safety & Nil Checks
- Always validate profile names through `profile.ValidateProfileName` (`Manager.{Get,Create,Delete,Exists}` in `internal/profile/profile.go` and `cmd/profile.go`) to block path traversal, hidden names, whitespace, and `"shared"`.
- `Manager.Get(name)` returns `(nil, nil)` when the profile directory does not exist; always check `err != nil || p == nil` before dereferencing `*profile.Profile`.

### Harnesses, Per-Session Isolation & Caching
- **Global follow:** commands changing the active profile or hub links call `followHarnesses` (`cmd/follow.go`). `ccp profile sync` runs full `OmpSync` when opted in plus `syncNamedHarnesses` (`builtinHarnesses` in `cmd/profile_ops.go`) for `--harness`.
- **Per-session isolated renders (`internal/profile/render*.go`):** `ccp run` renders isolated workspaces under `~/.ccp/state/render/<harness>/<key>/` (`render.go`, `render_agy.go`, `render_opencode.go`, `render_omp.go`, `render_pi.go`, `render_lock_{unix,other}.go`, `frontmatter.go`, `pathutil.go`).
- **Fingerprint & stamp invariants:**
  - Every input read during render or `OmpSync` must be hashed in `computeRenderFingerprint` (`render.go`) and `ompGlobalFingerprint` (`omp.go`): `hub.BundleManifestFile` (`bundle.yaml`), `hashManifestRules` (for unlinked harness-scoped hub rules), `hashHookDir`/`hashHooksUnderDir` (profile, manifest, and bundle hooks for `agy`), dual `follow` stats for `agyAllowlistEntries`, and global `plugins/*/mcp_config.json`.
  - Keep `ompGlobalConfigUsesClaudeProvider` (`omp.go`) fail-closed (`return true` when `~/.omp/agent/config.yml` is missing or unreadable YAML) so fast-path `omp` launches never leak `~/.claude` from another active profile.
- **CLI help contract & live probe:** `harness_contract.go` verifies CLI flag/subcommand parity and live `omp` zero-leak isolation (`ccp doctor --probe`). Keep the five `var <name> = map[string]bool{...}` declarations in `render_opencode.go`, `render_omp.go`, and `render_pi.go` as standalone multi-line literals (`contract_oracle.py` and `Verify*HelpContract` depend on them).
- **Project-scoped shims (`cmd/use.go`, `cmd/envfile.go`):** `ccp use <p> --harness <h>` writes `CCP_<H>_PROFILE` to `mise.local.toml` (`.envrc` fallback) and maintains shared pass-through shims in `~/.ccp/bin/harnesses/` (`CCP_BYPASS=1` bypasses).
- **Test hygiene:** keep harness tests in scratch `HOME` (`accountCmdEnv`); if running a local `./ccp` build touches `~/.gemini/config/plugins/ccp/hooks.json`, re-run the installed `ccp agy sync` afterward.

### Picker, Sources, Settings, Migrations, Symlinks
- **Picker (`internal/picker/`):** `picker.go` implements multi-select (`Model`), single-select (`SingleModel`), and multi-tab (`TabbedModel`); `fuzzy.go` scores `/` search queries without external fuzzy libraries.
- **Source system (`internal/source/`):** three layers — `registry*.go` (skills.sh, GitHub), `provider.go` (shared `fetchJSON` + `provider_git.go`, `provider_http.go`), and `installer.go` (`shadow.go`, `project.go`), with shared types/errors/URL/follow helpers in `types.go`.
- **Settings generation:** single-function pipeline `profile.GenerateSettings(manifest, paths, profileDir)` (`generator.go`) + `GenerateSettingsHooks` (`settings_generator.go`); never re-introduce processor chains or key fragments.
- **Migrations (`internal/migration/`):** consolidated legacy migrators live in `legacy_migrator.go`; macOS `KeychainStore.ListServices` (`credentials.go`) caches `login.keychain-db` service dumps keyed by path, size, mtime, and prefix.
- **Symlinks (`internal/symlink/`):** prefer relative symlinks; on macOS handle `/var` → `/private/var` via `filepath.EvalSymlinks()`, and resolve relative `os.Readlink` targets with `filepath.Dir(link)` before `os.Stat`.

## Anti-Patterns (Do NOT Re-introduce)

| Pattern | Why Removed |
|---------|-------------|
| Engines / Contexts | Premature abstraction for solo-dev CLI |
| Setting fragments | Per-key YAML replaced by full templates |
| `CLAUDE.md` `@import` parsing | High complexity for niche usage |
| Processor interface chains | Direct functions (`GenerateSettings`) suffice |
| Configurable data sharing | All session data dirs share unconditionally |
| Force-updating git tags | Prevents GitHub release CI from re-running |
| External fuzzy library | 70-line hand-rolled `fuzzy.go` scorer suffices |

## Build, Test & Verification

```bash
go build -o ccp ./cmd/ccp                                      # or: mise run build
go test -count=1 ./...                                         # Full suite
go test -race -count=1 ./internal/profile/... ./cmd/... ./internal/migration/...
go vet ./...
codegraph cycles                                               # Must report 0 circular imports
okf validate .okf                                              # Check OKF docs (.okf/index.md uses v0.2)
```

Read project knowledge with `okf find <query>` and `okf show <path#section>` before editing an unfamiliar area (`architecture/package-layout.md`, `cli/command-reference.md`, `decisions/harness-profile-management.md`).
