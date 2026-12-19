---
type: CLI Reference
title: Command reference
description: Every hordo command group with a one-line description and an example; hidden commands are marked.
tags: [cli, reference, commands]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: ccp-spec
    resource: "docs/ccp-spec.md, CLI Command Reference (removed 2026-09-14 by the OKF migration)"
    title: ccp product specification
  - id: dev-reference
    resource: "docs/dev-reference.md (removed 2026-09-14 by the OKF migration)"
    title: Developer reference
  - id: hidden-cmds
    resource: "cmd/*.go files declaring Hidden: true"
    title: Hidden command declarations
    last_modified: 2026-12-19
---

# Visibility

Power-user commands are hidden from `--help` but still work ([decision](/decisions/command-surface.md)).
Hidden commands:[^hidden-cmds] `codex`, `env`, `hub outdated`, `hub prune`, `hub protect`,
`hub unprotect`, `hub rename`, `agy`, `omp`, `opencode`, `pi`, `profile check`, `profile clone`, `profile diff`, `run`,
`session`, `usage`, `hook-adapt`. Flags: [command flags](/cli/command-flags.md).

# Core

| Command | Description | Example |
|---------|-------------|---------|
| `hordo init` | Migrate an existing `~/.claude` to `~/.hordo/hub` + default profile and install global `~/.hordo/bin` shims for all 6 harnesses | `hordo init` |
| `hordo migrate [--dry-run] [--accounts]` | Upgrade legacy `~/.ccp` installations (`ccp.toml`, `ccp.lock`, `antigravity-cli-ccp-*`, generated markers) and install/update global `~/.hordo/bin` shims; `--accounts` moves profile logins into named accounts (idempotent) | `hordo migrate --dry-run` |
| `hordo reset` | Undo hordo and restore `~/.claude`; the plan lists account folders and their orphaned logins | `hordo reset` |
| `hordo use <name> [--local]` | Set the project profile (`mise.toml`/`.envrc`, or `mise.local.toml` with `--local`) | `hordo use dev --local` |
| `hordo use <name> --harness <h> [--local]` | Configure project profile `HORDO_<H>_PROFILE` for `claude`, `agy`, `codex`, `opencode`, `omp`, or `pi` via `mise.local.toml` (`.envrc` fallback) and shared `~/.hordo/bin/` shims (`HORDO_BYPASS=1` skips shim) | `hordo use default --harness codex` |
| `hordo use --harness <h> --clear [--local]` | Remove project per-harness profile override and drop `~/.hordo/bin` from `_.path` when empty | `hordo use --harness agy --clear` |
| `hordo use <name> --accounts [--pool <p>]` | Deprecated (hidden): set the project profile and write a project shim `.ccp/bin/claude` that picks the profile's (or pool's) freest account; use `hordo account use` instead | `hordo use companyA --accounts` |
| `hordo use <name> -g` | Set the global profile (`~/.claude` symlink) | `hordo use quickfix -g` |
| `hordo use --show` | Show the current global profile, workspace profile (`CLAUDE_CONFIG_DIR`), `HORDO_*_PROFILE` overrides, and effective profile per harness | `hordo use --show` |
| `hordo which [--path] [--all] [--harness <h>] [--json]` | Show the active profile, or with `--all` / `--harness` the effective profile, source, account rule, and shim status per harness in the current folder | `hordo which --all` |
| `hordo account [list] [--json]` | List accounts with harness, profile, pool, email, 5-hour and weekly use, last use and token state; text output also shows unmanaged logins read-only (`Other logins (not accounts)`) | `hordo account` |
| `hordo account add <name> [<profile>] [--harness claude\|agy\|codex] [--pool <p>]` | Create a profile-bound `claude` account (default profile: current) or an unbound `agy`/`codex` account (omit `<profile>`), optionally in a pool; sign in via `hordo run --account <name>` | `hordo account add g1 --harness agy` |
| `hordo account remove <name> [--all] [--force]` | Delete an account's login (it can log in again), or with `--all` the login and its data (account folder; for agy also `~/.gemini/antigravity-cli-hordo-<name>/` and `~/.hordo/state/agy-settings/<name>.json`; for codex `codex-home/`); refused while a session runs on it, asks to confirm unless `--force` (alias `rm`) | `hordo account remove ca1` |
| `hordo account use [<name>\|auto\|auto:<pool>] [-g\|--profile <p>] [--harness <claude\|agy\|codex>] [--clear]` | Bind an [account rule](/decisions/profile-account-rule.md) to a profile (default: current) or globally (`-g` in `hordo.toml`); installs `~/.hordo/bin/<harness>` so plain `claude`, `agy`, or `codex` runs on it. No value prints the rule | `hordo account use auto -g --harness agy` |
| `hordo account token <name> [--clear]` | Store a `claude setup-token` token for a Claude account (stdin, or a no-echo prompt; never an argument) so `hordo run <profile> --account <name>` runs it on profiles it is not linked to; `--clear` deletes it ([decision](/decisions/account-tokens.md)) | `pbpaste \| hordo account token ca1` |
| `hordo account pool <name> <pool>\|--clear` | Put an account in a pool for `--account auto:<pool>`, or take it out (rewrites only the pool) | `hordo account pool ca1 company` |
| `hordo status` | Status and health; with accounts, each one's harness, profile, pool (POOL column), email, 5-hour and 7-day use, last use and token state (TOKEN column) | `hordo status` |
| `hordo doctor [--fix] [--probe [harness]]` | Diagnose (accounts with a missing profile or broken links; MCP servers only on one account; `~/.hordo/bin` shim integrity when present; on macOS, warns on orphan Claude Keychain items), with `--fix` repair, and with `--probe [harness]` run non-model flag/contract checks, `agy plugin validate --json`, live `omp` RPC no-leak probe, and temp-render checks for `agy`, `codex`, `opencode`, `omp`, and `pi` | `hordo doctor --probe` |
| `hordo usage` | Hub item usage across profiles (hidden) | `hordo usage` |
| `hordo env [<profile>]` | Configure a project env for a profile, optionally under an account (`auto`: shell format only) (hidden) | `hordo env default --account work1 --format=mise` |
| `hordo config init` | Write a default `hordo.toml` | `hordo config init` |
| `hordo config shell` | Print the `hordo-use` shell function | `hordo config shell >> ~/.zshrc` |
| `hordo bootstrap [--push]` | New-machine setup: sync sources, fix profiles; `--push` adds to chezmoi ([details](/features/bootstrap.md)) | `hordo bootstrap` |

# Profiles

| Command | Description | Example |
|---------|-------------|---------|
| `hordo profile create <name>` | Create a profile | `hordo profile create quickfix` |
| `hordo profile list` | List profiles | `hordo profile list` |
| `hordo profile check <name>` | Validate against the manifest (hidden) | `hordo profile check quickfix` |
| `hordo profile fix [name]` | Reconcile to the manifest | `hordo profile fix quickfix --dry-run` |
| `hordo profile delete <name>` | Delete; refused while a Claude account is linked to it (agy/codex accounts are unbound) | `hordo profile delete quickfix` |
| `hordo profile rename <old> <new>` | Rename (the new name is validated); linked accounts move with it | `hordo profile rename dev development` |
| `hordo profile clone <src> <new>` | Clone (hidden) | `hordo profile clone default dev` |
| `hordo profile diff <a> [b]` | Compare two profiles (hidden) | `hordo profile diff dev prod` |
| `hordo profile sync [name] [--harness h,...]` | Regenerate symlinks and settings.json; for the active profile, also a full sync of every opted-in harness (omp links included) | `hordo profile sync --harness agy,omp` |
| `hordo profile style [style\|none] [--profile <p>]` | List linked output styles or switch the profile's `outputStyle` in `settings-fragment.json`, `settings.json`, and opted-in global harnesses | `hordo profile style concise` |
| `hordo profile edit [name]` | Add/remove hub items | `hordo profile edit -i` |
| `hordo profile capture [name]` | Save manual settings edits as a fragment ([details](/reference/settings-templates.md)) | `hordo profile capture --dry-run` |

# Hub

| Command | Description | Example |
|---------|-------------|---------|
| `hordo hub list [type]` | List hub contents | `hordo hub list skills` |
| `hordo hub update [type/name]` | Update items from their source | `hordo hub update --all` |
| `hordo hub add <type> <path>` | Add an item | `hordo hub add skills ./my-skill` |
| `hordo hub add <type> <name> --from-profile` | Promote a profile item | `hordo hub add skills my-skill --from-profile=default` |
| `hordo hub show [type/name] [-i]` | Show item details and users | `hordo hub show skills/git-basics` |
| `hordo hub edit <type>/<name>` | Edit in `$EDITOR` | `hordo hub edit rules/tone.md` |
| `hordo hub remove [type/name] [-i]` | Remove (offers copy to profiles) | `hordo hub remove skills/old-skill` |
| `hordo hub rename <type>/<name> <new>` | Rename (hidden) | `hordo hub rename skills/old new` |
| `hordo hub prune` | Remove orphans (hidden) | `hordo hub prune -i` |
| `hordo hub protect [type/name...]` | Protect from pruning (hidden) | `hordo hub protect skills/debug` |
| `hordo hub unprotect [type/name...]` | Remove protection (hidden) | `hordo hub unprotect skills/debug` |

# Bundles

| Command | Description | Example |
|---------|-------------|---------|
| `hordo bundle create <name>` | Compose a bundle (interactive or `--skill`/`--hook`… flags) | `hordo bundle create impeccable` |
| `hordo bundle list` / `show <name>` / `remove <name>` | Inspect and remove | `hordo bundle show impeccable` |

Link a bundle with `hordo link <profile> bundles/<name>` ([bundles](/features/bundles.md)).

# Sources

| Command | Description | Example |
|---------|-------------|---------|
| `hordo find <query>` | Search skills.sh (`-r github` for GitHub) | `hordo find testing` |
| `hordo install [source] [items]` | Install from a source as shadow links, or replay `hordo.toml` + `hordo.lock`; `--link <profile>` also links it (`.` = active); `--clone` makes an editable local copy | `hordo install owner/repo skills/x --link .` |
| `hordo source add/list/update/remove` | Manage sources | `hordo source update` |

Workflow and discovery layouts: [source system](/features/source-system.md).

# Project, plugins, templates, linking, workflow

| Command | Description | Example |
|---------|-------------|---------|
| `hordo project add [items...] [-i]` | Copy hub items into the project's `.claude/` | `hordo project add skills/coding` |
| `hordo project install [source] [items...] [--link]` | Install from a source into the project (copy; `--link`: link, recorded in the project's `hordo.toml`). No arguments: recreate the project's links | `hordo project install owner/repo skills/x --link` |
| `hordo project update [source]` | Update the sources in the project's `hordo.toml` and its `hordo.lock` | `hordo project update` |
| `hordo project list` / `remove [items...]` | Inspect and remove project items | `hordo project remove skills/coding` |
| `hordo plugin list <owner/repo>` | List marketplace plugins | `hordo plugin list EveryInc/compound-engineering-plugin` |
| `hordo plugin add <source>` | Install a plugin | `hordo plugin add owner/repo@plugin-name` |
| `hordo plugin update [name]` | Update plugins | `hordo plugin update --all` |
| `hordo template list/show/create/extract/edit/delete` | Settings templates ([details](/reference/settings-templates.md)) | `hordo template extract opus --from default` |
| `hordo link [profile] [path]` | Link a hub item (interactive without args) | `hordo link quickfix skills/vue-dev` |
| `hordo unlink <profile> <path>` | Unlink a hub item | `hordo unlink quickfix skills/vue-dev` |
| `hordo session [<profile>]` | Shell with the profile active, optionally under an account (`auto` picks among the profile's accounts; `auto:<pool>` among pool members already linked to the profile, never a relink) (hidden) | `hordo session --account work2` |
| `hordo run [<profile>] [--style <name\|none>] [--account <name>\|auto\|auto:<pool>] [-- [<cmd>] [args...]]` | Run `claude`, `agy`, `codex`, `opencode`, `omp`, `pi`, or any command with a profile active (when `<profile>` and `--account` are omitted, reads `HORDO_<H>_PROFILE` for the target harness; isolates `agy`, `codex`, `opencode`, `omp`, `pi` via per-session renders when needed; `--style` overrides output style; hidden) | `hordo run dev --style concise -- agy` |

# omp (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `hordo omp link <items...>` | Link skills, agents, commands into `~/.omp/agent/` (picker without args) | `hordo omp link skills/debugging` |
| `hordo omp unlink <items...>` | Remove hordo links (picker without args, `--all` for everything) | `hordo omp unlink --all` |
| `hordo omp sync [profile]` | Mirror a profile and regenerate `RULES.md` | `hordo omp sync dev` |
| `hordo omp list [profile] [--json]` | Links and diff (missing/stale/ignored) | `hordo omp list` |
| `hordo omp --profile <name> <cmd>` | Target an omp named profile | `hordo omp --profile work sync` |
| `hordo doctor --verify-omp` | Ask a live omp what its prompt carries | `hordo doctor --verify-omp` |

Behavior: [omp integration](/features/omp/overview.md).

# opencode (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `hordo opencode sync [profile]` | Write converted copies of a profile's agents and commands, and its output style, into `~/.config/opencode` (default: active profile); opts in to following | `hordo opencode sync` |

Behavior: [opencode integration](/features/opencode.md).

# agy (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `hordo agy sync [profile]` | Link `AGENTS.md` and skills, write converted rules and agents, the output style (`GEMINI.md`) and the `plugins/hordo/` plugin (hooks, commands, MCP servers) into `~/.gemini/config` (default: active profile); opts in to following | `hordo agy sync` |
| `hordo hook-adapt <harness> <event> [hooks-file]` | Run by `agy` or `codex`, not by hand: lowers harness hook payloads through the canonical Hook IR, runs the profile's Claude Code hooks, and prints their answer in the harness's JSON format (`agy block-custom-agents` enforces `[agy].custom_agents = false`) | — |

Behavior: [agy integration](/features/agy.md).

# codex (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `hordo codex sync [profile]` | Mirror `AGENTS.md` (merged context + rules + style), linked `skills/` and `prompts/`, TOML `agents/*.toml`, and `hooks.json` (`0600`) into `CODEX_HOME` (default `~/.codex`); never writes global `config.toml`; opts in to following | `hordo codex sync` |
| `hordo codex status` (or `list`) | Show the synced profile and managed copies/links under `CODEX_HOME` | `hordo codex status` |
| `hordo codex remove` | Remove hordo-owned copies, links, style carrier, and follow state for `codex` | `hordo codex remove` |

Behavior: [codex integration](/features/codex.md).

# pi (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `hordo pi sync [profile]` | Mirror a profile (merge `CLAUDE.md` + rules into `AGENTS.md`, link `skills/` and `prompts/`, write output style into `APPEND_SYSTEM.md`) into `pi`'s agent directory (default: active profile); opts in to following | `hordo pi sync` |
| `hordo pi remove` | Remove hordo-owned copies, links, output-style carriers, state, and follow marker for `pi` | `hordo pi remove` |

Behavior: [output styles](/features/output-styles.md).

[^hidden-cmds]: Hidden command declarations
