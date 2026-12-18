<div align="center">

<img src="docs/assets/hero.png" alt="ccp - One Hub. Six Harnesses. Zero Drift." width="100%" />

<p>
  <a href="https://github.com/samhvw8/claude-code-profile/releases/tag/v0.72.1"><img src="https://img.shields.io/badge/release-v0.72.1-E07A5F?style=flat-square" alt="Release v0.72.1" /></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/go-1.27.1-38BDF8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.1" /></a>
  <a href="verify/formal/"><img src="https://img.shields.io/badge/verified-TLA%2B%20%26%20Lean%204-2EA043?style=flat-square" alt="TLA+ and Lean 4 Verified" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-8B949E?style=flat-square" alt="MIT License" /></a>
</p>

<p>
  <strong>Manage skills, agents, hooks, rules, settings templates, and accounts from one central hub across six coding agents.</strong>
</p>

<p>
  <a href="#installation">Install</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#six-built-in-harnesses">Six Harnesses</a> ·
  <a href="#cross-harness-hook-ir">Hook IR</a> ·
  <a href="#accounts-and-pools">Accounts</a> ·
  <a href="#command-reference">Commands</a> ·
  <a href="#verification">Verification</a>
</p>

</div>

---

Coding agents each expect their own folder, rule frontmatter, hook wire format, and login store. Editing copies in six places creates drift immediately.

`ccp` keeps one hub of skills, agents, hooks, rules, commands, output styles, and complete `settings.json` templates in `~/.ccp/hub/`. Profiles link what each workflow needs, render isolated snapshots per session, translate Claude Code hooks onto Codex CLI and Antigravity (`agy`), and let plain binaries inherit the current workspace profile through `~/.ccp/bin/` shims.

## What ccp Gives You

- **One central hub (`~/.ccp/hub/`):** Store skills, agents, hooks, rules, commands, output styles, and `settings-templates/` once and link them into any profile.
- **Six built-in harnesses:** Keep **Claude Code**, **Codex CLI**, **Antigravity (`agy`)**, **omp**, **opencode**, and **pi** aligned with the active profile.
- **Cross-harness Hook IR (`ccp hook-adapt`):** Translate Claude `hooks.json` rules, tool matchers, and JSON decisions onto Codex's 14 hook events (`apply_patch` -> `Edit`/`Write`, `spawn_agent` -> `Agent`/`Task`) and `agy`'s plugin hook contract.
- **Isolated concurrent sessions:** `ccp run` materializes content-addressed snapshots under `~/.ccp/state/render/` so concurrent terminals on different profiles never touch global configs.
- **Multi-account & quota-aware selection:** Run one Claude profile under multiple logins or pools (`auto:<pool>`), plus unbound multi-account credentials for `agy` and `codex`.
- **Workspace profile inheritance:** Global shims in `~/.ccp/bin/` resolve the active profile per directory (`CCP_<H>_PROFILE` > `CLAUDE_CONFIG_DIR` > global `~/.claude` link).

## Installation

Install the prebuilt binary with [mise](https://mise.jdx.dev):

```bash
mise use -g github:samhvw8/claude-code-profile
```

Or install with Go:

```bash
go install github.com/samhvw8/claude-code-profile/cmd/ccp@latest
```

Or build from source:

```bash
git clone https://github.com/samhvw8/claude-code-profile
cd claude-code-profile
go build -o ccp ./cmd/ccp
```

## Quick Start

```bash
# 1. Migrate ~/.claude into ~/.ccp/{hub,profiles/default} and install ~/.ccp/bin shims
ccp init

# 2. Search and install skills or packs from GitHub / skills.sh
ccp find debugging
ccp install owner/repo skills/debugging --link default

# 3. Create a purpose-built profile and switch to it in this repo
ccp profile create work --template opus-full --skills debugging
ccp use work

# 4. Inspect effective profiles across all six agents and run isolation probes
ccp which --all
ccp doctor --probe all
```

## Architecture

<div align="center">
  <img src="docs/assets/architecture.png" alt="ccp Composable Brick Architecture: store, plan, tree, hookadapt across six harnesses" width="100%" />
</div>

`ccp` separates mechanism into four small internal packages (`store` atomic locks, `plan` pure launch precedence, `tree` content-addressed snapshots & owned-file ledgers, and `hookadapt` the two-layer Hook IR) under a declarative six-harness registry (`internal/harness`).

```text
~/.ccp/
├── hub/                        # Single source of truth
│   ├── skills/
│   ├── agents/
│   ├── hooks/
│   ├── rules/
│   ├── commands/
│   ├── output-styles/
│   └── settings-templates/
├── profiles/
│   ├── default/                # Active Claude profile (CLAUDE.md, settings.json, symlinks, profile.toml)
│   └── shared/                 # Shared runtime data (tasks, todos, history)
├── accounts/                   # Per-login folders for claude, agy, and codex
├── sources/                    # Cloned upstream git/package repositories (pinned in ccp.lock)
├── bin/                        # Global shims on PATH (claude, codex, agy, opencode, omp, pi)
├── state/
│   ├── render/                 # Content-addressed immutable per-session snapshots
│   └── <harness>.json          # Owned-file ledgers (never deletes user-authored files)
├── ccp.toml                    # Global settings, rules, and installed sources
└── ccp.lock                    # Pinned commit SHAs for reproducible bootstrap

~/.claude -> ~/.ccp/profiles/default
```

## Six Built-in Harnesses

Every non-Claude harness stays opt-in until you run its first `ccp <harness> sync` (or `ccp profile sync --harness <h>`). After that, `ccp use -g`, `ccp link`, `ccp unlink`, `ccp profile sync`, and `ccp bootstrap` keep all opted-in harnesses synchronized.

| Harness | Global Target | Mirrored Assets | Session Isolation (`ccp run`) | Multi-Account |
|---------|---------------|-----------------|-------------------------------|---------------|
| **Claude Code** | `~/.claude` | Native hub symlinks, `CLAUDE.md`, compiled `settings.json` | `CLAUDE_CONFIG_DIR` | Bound logins + pools (`--account auto:<pool>`) |
| **Codex CLI** | `~/.codex` | `AGENTS.md`, skills (via hop symlinks), prompts, `agents/*.toml`, adapted `hooks.json` | `CODEX_HOME` snapshot + `mcp.json` injection | Unbound `codex-home/auth.json` + LRU pools |
| **Antigravity (`agy`)** | `~/.gemini/config` | `AGENTS.md`/`GEMINI.md`, skill links, rules, `agents/`, `plugins/ccp/` (hooks, MCP, commands) | Per-session `--gemini_dir` snapshot + `plugins/` allowlist | Unbound `--app_data_dir` tokens + quota pick |
| **omp (`oh-my-pi`)** | `~/.omp/agent` | `AGENTS.md`, `RULES.md`, skills, commands, agents, output style | `overlay.yml` / isolated agent config | Uses native `omp` providers |
| **opencode** | `~/.config/opencode` | Agents, commands, output style rules | `OPENCODE_CONFIG_DIR` snapshot | Uses native `opencode` providers |
| **pi** | `~/.pi/agent` | `AGENTS.md`, skills, `prompts/`, `APPEND_SYSTEM.md` | `CCP_PI_AGENT_DIR` / `--agent-dir` | Uses native `pi` providers |

> [!TIP]
> Set `[agy] custom_agents = false` in a profile's `profile.toml` to skip mirroring `agents/*.md` into `agy` and attach a fail-closed `PreToolUse` gate blocking `define_subagent` and non-built-in `invoke_subagent` types.

## Cross-Harness Hook IR

Claude Code hooks (`~/.ccp/hub/hooks/*/hooks.json`) compile through `internal/hookadapt` instead of running raw across mismatched agents:

| Step | Claude Source | Codex Lowering (`CodexCodec`) | Agy Lowering (`AgyCodec`) |
|------|---------------|-------------------------------|---------------------------|
| **Static compile** | `Spec` rules from `hooks.json` | Filters 14 Codex events + command handlers; warns on unhooked hosted tools (`WebSearch`, `WebFetch`); keeps raw rules in `claude-hooks.json` (`0600`) | Filters 5 `agy` events + command handlers; skips scripts your own `hooks.json` already runs |
| **Matcher rewrite** | Regex (`Write\|Edit`, `Bash`, `Task`) | `Edit`/`Write`/`MultiEdit` -> `apply_patch`, `Task`/`Agent` -> `spawn_agent`; complex regexes pass through `hook-adapt` | `Bash` -> `run_command\|manage_task`, `Edit` -> `edit_file\|replace_file_content`, etc. |
| **Runtime Decode** | Native Claude payload | Normalizes `apply_patch` (`file_path`, `Write`/`Edit` on mixed/add patches) & `spawn_agent` (`Agent`/`Task`) with `CCP_HARNESS=codex` | Normalizes tool calls, args, and `mcp__<server>__<tool>` with `CCP_HARNESS=agy` |
| **Runtime Encode** | Hook stdout / exit code `2` | Maps `additionalContext`, blocks `PostToolUse` / `Stop` (`continue: false` wins), validates `updatedInput.command`, omits `ask` safely on `PreToolUse` | Stashes tool context safely under flock to the next `PreInvocation`, maps `overwrite` and `terminationBehavior` |

## Accounts and Pools

Each account keeps its own credentials in `~/.ccp/accounts/<name>/` while reading skills, rules, and templates from the profile.

```bash
# Claude accounts (bound to a profile, optional pool)
ccp account add work1 work --pool company
ccp account add work2 work --pool company
ccp run work --account auto:company        # picks account with most quota left

# Unbound agy & codex accounts (usable on any profile)
ccp account add agy1 --harness agy
ccp account add cdx1 --harness codex
ccp run work --account agy1 -- --model gemini-3-pro

# Bind an account rule so plain binaries in ~/.ccp/bin follow it
ccp account use auto:company --profile work
ccp account use cdx1 --harness codex --profile work
```

### Workspace Profile Inheritance

Every global shim in `~/.ccp/bin/` resolves profiles in strict order (`CCP_BYPASS=1` skips all overrides and runs the real underlying binary):

1. `CCP_<HARNESS>_PROFILE` set in the directory's `mise.toml` (written by `ccp use <profile> --harness <h>`)
2. Workspace `CLAUDE_CONFIG_DIR` (written by `ccp use <profile>`)
3. Global `~/.claude` symlink (`ccp use <profile> -g`)

```bash
cd ~/work/api
ccp use work
ccp use personal --harness codex
ccp which --all --json
```

## Command Reference

<details>
<summary><strong>Core: Init, Switching, Status, Diagnostics, and Accounts</strong></summary>

| Command | Description |
|---------|-------------|
| `ccp init [--dry-run] [--force]` | Migrate `~/.claude` into `~/.ccp/` and install `~/.ccp/bin/` shims |
| `ccp use <profile> [-g] [--harness <h>] [--clear] [--show]` | Set or inspect active global or workspace profile |
| `ccp which [-a\|--all] [-H\|--harness <h>] [-j\|--json] [--path]` | Inspect effective profiles, sources, account rules, and shims |
| `ccp status [-j\|--json]` | Show active profile, synced harnesses, and account usage |
| `ccp account [list\|add\|pool\|use\|remove]` | Manage Claude/agy/codex credential folders, pools, and default rules |
| `ccp doctor [--fix] [--probe <harness\|all>] [--verify-omp]` | Diagnose links, run live harness isolation probes, and repair issues |
| `ccp migrate [--dry-run]` | Install or refresh `~/.ccp/bin/` global harness shims |
| `ccp reset [--force]` | Remove ccp ownership and restore `~/.claude` cleanly |

</details>

<details>
<summary><strong>Profiles, Templates & Output Styles</strong></summary>

| Command | Description |
|---------|-------------|
| `ccp profile create <name> [-i] [--from <p>] [--template <t>]` | Create a profile from flags, interactively, or cloned from another |
| `ccp profile list [-j\|--json]` | List all profiles |
| `ccp profile edit <name>` | Add or remove linked hub items |
| `ccp profile capture [name] [--dry-run]` | Capture manual `settings.json` changes into the profile fragment |
| `ccp profile check <name>` / `fix [name] [-f] [--all]` | Detect and repair broken links or manifest drift |
| `ccp profile sync [name] [--all] [--harness <h>] [-f]` | Regenerate profile links, `settings.json`, and opted-in harnesses |
| `ccp profile style [style\|none] [--profile <name>]` | Inspect or set the active output style across Claude and mirrored agents |
| `ccp profile delete <name> [-f]` | Delete a profile |
| `ccp template [list\|show\|create\|edit\|extract\|delete]` | Manage complete `settings.json` base templates |

</details>

<details>
<summary><strong>Hub, External Sources & Machine Bootstrap</strong></summary>

| Command | Description |
|---------|-------------|
| `ccp hub [list\|add\|show\|edit\|update\|remove]` | Manage hub skills, agents, hooks, rules, commands, and styles |
| `ccp link [profile] [item]` / `unlink <profile> <item>` | Link or unlink hub items on a profile |
| `ccp find <query>` | Search skills.sh or GitHub registries |
| `ccp source [add\|list\|install\|update\|remove]` | Track upstream git/HTTP repositories in `ccp.toml` + `ccp.lock` |
| `ccp install [source] [items...] [--link <p>] [--clone]` | Shadow-link or clone upstream items into `~/.ccp/hub/` |
| `ccp bootstrap [--push]` | Reinstall sources at `ccp.lock` commits and sync all profiles on a new machine |

</details>

<details>
<summary><strong>Other Harnesses (Sync, Status & Clean Removal)</strong></summary>

Each subcommand mirrors the profile safely with owned-file tracking so user files stay untouched:

- `ccp codex [sync|status|remove] [profile]`
- `ccp agy [sync|status|remove] [profile]`
- `ccp opencode [sync|status|remove] [profile]`
- `ccp omp [sync|link|unlink|list] [profile]`
- `ccp pi [sync|status|remove] [profile]`

</details>

## Verification

State transitions, lock boundaries, precedence rules, and adapter safety invariants in `ccp` are formally specified and machine-checked under [`verify/formal/`](verify/formal/):

- **TLA+ (`everystate`):** [`ImmutableRenderAndAccount.tla`](verify/formal/ImmutableRenderAndAccount.tla) and [`OwnedSyncAndReset.tla`](verify/formal/OwnedSyncAndReset.tla) verified exhaustively and across 20,000 simulated traces per model.
- **Lean 4:** [`PlanAndPickProofs.lean`](verify/formal/lean/PlanAndPickProofs.lean) and [`TreeAndIsolationProofs.lean`](verify/formal/lean/TreeAndIsolationProofs.lean) proving precedence, bypass isolation, and cross-profile pool safety.
- **Go Fuzzing & End-to-End Harness:** Fuzz targets across `store`, `plan`, `tree`, `profile`, and `hookadapt`, `-race` stress tests, and 7 real-binary E2E journeys in `mise run verify`.

## Development

```bash
go build -o ccp ./cmd/ccp   # Build binary
go test ./...               # Run test suite
mise run verify             # Run go vet, 7 real-binary E2E scenarios, and formal checks
```

## License

MIT
