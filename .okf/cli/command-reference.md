---
type: CLI Reference
title: Command reference
description: Every ccp command group with a one-line description and an example; hidden commands are marked.
tags: [cli, reference, commands]
generated: { by: claude-code/claude-opus-5-5, at: 2026-11-30T11:00:00Z }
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
    last_modified: 2026-09-14
---

# Visibility

Power-user commands are hidden from `--help` but still work ([decision](/decisions/command-surface.md)).
Hidden as of 2026-09-14:[^hidden-cmds] `auto`, `codex`, `env`, `harness`, `hub outdated`, `hub prune`, `hub protect`,
`hub unprotect`, `hub rename`, `agy`, `omp`, `opencode`, `pi`, `profile check`, `profile clone`, `profile diff`, `run`,
`session`, `usage`. Flags: [command flags](/cli/command-flags.md).

# Core

| Command | Description | Example |
|---------|-------------|---------|
| `ccp init` | Migrate an existing `~/.claude` to hub + default profile and install global `~/.ccp/bin` shims for all 6 harnesses | `ccp init` |
| `ccp migrate` | Run migrations from older ccp versions and install/update global `~/.ccp/bin` shims; `--accounts` (opt-in) moves each profile's Claude login into the account of the same name | `ccp migrate --accounts --dry-run` |
| `ccp reset` | Undo ccp and restore `~/.claude`; the plan lists account folders and their orphaned logins | `ccp reset` |
| `ccp use <name> [--local]` | Set the project profile (`mise.toml`/`.envrc`, or `mise.local.toml` with `--local`) | `ccp use dev --local` |
| `ccp use <name> --harness <h> [--local]` | Configure project profile `CCP_<H>_PROFILE` for `claude`, `agy`, `codex`, `opencode`, `omp`, or `pi` via `mise.local.toml` (`.envrc` fallback) and shared `~/.ccp/bin/harnesses/` shims (`CCP_BYPASS=1` skips shim) | `ccp use default --harness codex` |
| `ccp use --harness <h> --clear [--local]` | Remove project per-harness profile override and drop `~/.ccp/bin/harnesses` from `_.path` when empty | `ccp use --harness agy --clear` |
| `ccp use <name> --accounts [--pool <p>]` | Deprecated (hidden): set the project profile and write a project shim `.ccp/bin/claude` that picks the profile's (or pool's) freest account; use `ccp account use` instead | `ccp use companyA --accounts` |
| `ccp use <name> -g` | Set the global profile (`~/.claude` symlink) | `ccp use quickfix -g` |
| `ccp use --show` | Show the current global profile, workspace profile (`CLAUDE_CONFIG_DIR`), `CCP_*_PROFILE` overrides, and effective profile per harness | `ccp use --show` |
| `ccp which [--path] [--all] [--harness <h>] [--json]` | Show the active profile, or with `--all` / `--harness` the effective profile, source, account rule, and shim status per harness in the current folder | `ccp which --all` |
| `ccp account [list] [--json]` | List accounts with harness, profile, pool, email, 5-hour and weekly use, last use and token state; text output also shows unmanaged logins read-only (`Other logins (not accounts)`) | `ccp account` |
| `ccp account add <name> [<profile>] [--harness claude\|agy\|codex] [--pool <p>]` | Create a profile-bound `claude` account (default profile: current) or an unbound `agy`/`codex` account (omit `<profile>`), optionally in a pool; sign in via `ccp run --account <name>` | `ccp account add g1 --harness agy` |
| `ccp account remove <name> [--all] [--force]` | Delete an account's login (it can log in again), or with `--all` the login and its data (account folder; for agy also `~/.gemini/antigravity-cli-ccp-<name>/` and `~/.ccp/state/agy-settings/<name>.json`; for codex `codex-home/`); refused while a session runs on it, asks to confirm unless `--force` (alias `rm`) | `ccp account remove ca1` |
| `ccp account use [<name>\|auto\|auto:<pool>] [-g\|--profile <p>] [--harness <claude\|agy\|codex>] [--clear]` | Bind an [account rule](/decisions/profile-account-rule.md) to a profile (default: current) or globally (`-g` in `ccp.toml`); installs `~/.ccp/bin/<harness>` so plain `claude`, `agy`, or `codex` runs on it. No value prints the rule | `ccp account use auto -g --harness agy` |
| `ccp account token <name> [--clear]` | Store a `claude setup-token` token for a Claude account (stdin, or a no-echo prompt; never an argument) so `ccp run <profile> --account <name>` runs it on profiles it is not linked to; `--clear` deletes it ([decision](/decisions/account-tokens.md)) | `pbpaste \| ccp account token ca1` |
| `ccp account pool <name> <pool>\|--clear` | Put an account in a pool for `--account auto:<pool>`, or take it out (rewrites only the pool) | `ccp account pool ca1 company` |
| `ccp status` | Status and health; with accounts, each one's harness, profile, pool (POOL column), email, 5-hour and 7-day use, last use and token state (TOKEN column) | `ccp status` |
| `ccp doctor [--fix] [--probe [harness]]` | Diagnose (accounts with a missing profile or broken links; MCP servers only on one account; `~/.ccp/bin/harnesses` shim integrity when present; on macOS, warns on orphan Claude Keychain items), with `--fix` repair, and with `--probe [harness]` run non-model flag/contract checks, `agy plugin validate --json`, live `omp` RPC no-leak probe, and temp-render checks for `agy`, `codex`, `opencode`, `omp`, and `pi` | `ccp doctor --probe` |
| `ccp usage` | Hub item usage across profiles (hidden) | `ccp usage` |
| `ccp env [<profile>]` | Configure a project env for a profile, optionally under an account (`auto`: shell format only) (hidden) | `ccp env default --account work1 --format=mise` |
| `ccp config init` | Write a default `ccp.toml` | `ccp config init` |
| `ccp config shell` | Print the `ccp-use` shell function | `ccp config shell >> ~/.zshrc` |
| `ccp bootstrap [--push]` | New-machine setup: sync sources, fix profiles; `--push` adds to chezmoi ([details](/features/bootstrap.md)) | `ccp bootstrap` |

# Profiles

| Command | Description | Example |
|---------|-------------|---------|
| `ccp profile create <name>` | Create a profile | `ccp profile create quickfix` |
| `ccp profile list` | List profiles | `ccp profile list` |
| `ccp profile check <name>` | Validate against the manifest (hidden) | `ccp profile check quickfix` |
| `ccp profile fix [name]` | Reconcile to the manifest | `ccp profile fix quickfix --dry-run` |
| `ccp profile delete <name>` | Delete; refused while a Claude account is linked to it (agy accounts only get a note) | `ccp profile delete quickfix` |
| `ccp profile rename <old> <new>` | Rename (the new name is validated); linked accounts move with it | `ccp profile rename dev development` |
| `ccp profile clone <src> <new>` | Clone (hidden) | `ccp profile clone default dev` |
| `ccp profile diff <a> [b]` | Compare two profiles (hidden) | `ccp profile diff dev prod` |
| `ccp profile sync [name] [--harness h,...]` | Regenerate symlinks and settings.json; for the active profile, also a full sync of every opted-in harness (omp links included) | `ccp profile sync --harness agy,omp` |
| `ccp profile style [style\|none] [--profile <p>]` | List linked output styles or switch the profile's `outputStyle` in `settings-fragment.json`, `settings.json`, and opted-in global harnesses | `ccp profile style concise` |
| `ccp profile edit [name]` | Add/remove hub items | `ccp profile edit -i` |
| `ccp profile capture [name]` | Save manual settings edits as a fragment ([details](/reference/settings-templates.md)) | `ccp profile capture --dry-run` |

# Hub

| Command | Description | Example |
|---------|-------------|---------|
| `ccp hub list [type]` | List hub contents | `ccp hub list skills` |
| `ccp hub update [type/name]` | Update items from their source | `ccp hub update --all` |
| `ccp hub add <type> <path>` | Add an item | `ccp hub add skills ./my-skill` |
| `ccp hub add <type> <name> --from-profile` | Promote a profile item | `ccp hub add skills my-skill --from-profile=default` |
| `ccp hub show [type/name] [-i]` | Show item details and users | `ccp hub show skills/git-basics` |
| `ccp hub edit <type>/<name>` | Edit in `$EDITOR` | `ccp hub edit rules/tone.md` |
| `ccp hub remove [type/name] [-i]` | Remove (offers copy to profiles) | `ccp hub remove skills/old-skill` |
| `ccp hub rename <type>/<name> <new>` | Rename (hidden) | `ccp hub rename skills/old new` |
| `ccp hub prune` | Remove orphans (hidden) | `ccp hub prune -i` |
| `ccp hub protect [type/name...]` | Protect from pruning (hidden) | `ccp hub protect skills/debug` |
| `ccp hub unprotect [type/name...]` | Remove protection (hidden) | `ccp hub unprotect skills/debug` |

# Bundles

| Command | Description | Example |
|---------|-------------|---------|
| `ccp bundle create <name>` | Compose a bundle (interactive or `--skill`/`--hook`… flags) | `ccp bundle create impeccable` |
| `ccp bundle list` / `show <name>` / `remove <name>` | Inspect and remove | `ccp bundle show impeccable` |

Link a bundle with `ccp link <profile> bundles/<name>` ([bundles](/features/bundles.md)).

# Sources

| Command | Description | Example |
|---------|-------------|---------|
| `ccp find <query>` | Search skills.sh (`-r github` for GitHub) | `ccp find testing` |
| `ccp install [source] [items]` | Install from a source as shadow links, or replay `ccp.toml` + `ccp.lock`; `--link <profile>` also links it (`.` = active); `--clone` makes an editable local copy | `ccp install owner/repo skills/x --link .` |
| `ccp source add/list/update/remove` | Manage sources | `ccp source update` |

Workflow and discovery layouts: [source system](/features/source-system.md).

# Project, plugins, templates, linking, workflow

| Command | Description | Example |
|---------|-------------|---------|
| `ccp project add [items...] [-i]` | Copy hub items into the project's `.claude/` | `ccp project add skills/coding` |
| `ccp project install [source] [items...] [--link]` | Install from a source into the project (copy; `--link`: link, recorded in the project's `ccp.toml`). No arguments: recreate the project's links | `ccp project install owner/repo skills/x --link` |
| `ccp project update [source]` | Update the sources in the project's `ccp.toml` and its `ccp.lock` | `ccp project update` |
| `ccp project list` / `remove [items...]` | Inspect and remove project items | `ccp project remove skills/coding` |
| `ccp plugin list <owner/repo>` | List marketplace plugins | `ccp plugin list EveryInc/compound-engineering-plugin` |
| `ccp plugin add <source>` | Install a plugin | `ccp plugin add owner/repo@plugin-name` |
| `ccp plugin update [name]` | Update plugins | `ccp plugin update --all` |
| `ccp template list/show/create/extract/edit/delete` | Settings templates ([details](/reference/settings-templates.md)) | `ccp template extract opus --from default` |
| `ccp link [profile] [path]` | Link a hub item (interactive without args) | `ccp link quickfix skills/vue-dev` |
| `ccp unlink <profile> <path>` | Unlink a hub item | `ccp unlink quickfix skills/vue-dev` |
| `ccp auto [--path]` | Profile from `.ccp.yaml` (hidden) | `ccp auto --path` |
| `ccp session [<profile>]` | Shell with the profile active, optionally under an account (`auto` picks among the profile's accounts; `auto:<pool>` among pool members already linked to the profile, never a relink) (hidden) | `ccp session --account work2` |
| `ccp run [<profile>] [--style <name\|none>] [--account <name>\|auto\|auto:<pool>] [-- [<cmd>] [args...]]` | Run `claude`, `agy`, `codex`, `opencode`, `omp`, `pi`, or any command with a profile active (when `<profile>` and `--account` are omitted, reads `CCP_<H>_PROFILE` for the target harness; isolates `agy`, `codex`, `opencode`, `omp`, `pi` via per-session renders when needed; `--style` overrides output style; hidden) | `ccp run dev --style concise -- agy` |

# omp (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `ccp omp link <items...>` | Link skills, agents, commands into `~/.omp/agent/` (picker without args) | `ccp omp link skills/debugging` |
| `ccp omp unlink <items...>` | Remove ccp links (picker without args, `--all` for everything) | `ccp omp unlink --all` |
| `ccp omp sync [profile]` | Mirror a profile and regenerate `RULES.md` | `ccp omp sync dev` |
| `ccp omp list [profile] [--json]` | Links and diff (missing/stale/ignored) | `ccp omp list` |
| `ccp omp --profile <name> <cmd>` | Target an omp named profile | `ccp omp --profile work sync` |
| `ccp doctor --verify-omp` | Ask a live omp what its prompt carries | `ccp doctor --verify-omp` |

Behavior: [omp integration](/features/omp/overview.md).

# opencode (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `ccp opencode sync [profile]` | Write converted copies of a profile's agents and commands, and its output style, into `~/.config/opencode` (default: active profile); opts in to following | `ccp opencode sync` |

Behavior: [opencode integration](/features/opencode.md).

# agy (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `ccp agy sync [profile]` | Link `AGENTS.md` and skills, write converted rules and agents, the output style (`GEMINI.md`) and the `plugins/ccp/` plugin (hooks, commands, MCP servers) into `~/.gemini/config` (default: active profile); opts in to following | `ccp agy sync` |
| `ccp hook-adapt agy <event> <hooks-file>` | Run by agy, not by hand: runs the profile's Claude Code hooks for an agy hook event and prints their answer in agy's format | — |

Behavior: [agy integration](/features/agy.md).

# codex (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `ccp codex sync [profile]` | Mirror `AGENTS.md` (merged context + rules + style), linked `skills/` and `prompts/`, TOML `agents/*.toml`, and `hooks.json` (`0600`) into `CODEX_HOME` (default `~/.codex`); never writes global `config.toml`; opts in to following | `ccp codex sync` |
| `ccp codex status` (or `list`) | Show the synced profile and managed copies/links under `CODEX_HOME` | `ccp codex status` |
| `ccp codex remove` | Remove ccp-owned copies, links, style carrier, and follow state for `codex` | `ccp codex remove` |

Behavior: [codex integration](/features/codex.md).

# pi (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `ccp pi sync [profile]` | Mirror a profile via embedded `harnesses/pi.toml` (merge `CLAUDE.md` + rules into `AGENTS.md`, link `skills/` and `prompts/`, write output style into `APPEND_SYSTEM.md`) into `pi`'s agent directory (default: active profile); opts in to following | `ccp pi sync` |
| `ccp pi remove` | Remove ccp-owned copies, links, output-style carriers, state, and legacy follow marker for `pi` | `ccp pi remove` |

Behavior: [output styles](/features/output-styles.md).

# harness (hidden)

| Command | Description | Example |
|---------|-------------|---------|
| `ccp harness list [--json]` | List embedded built-in harnesses and custom plugins in `~/.ccp/harnesses/` and on `PATH` (`ccp-harness-<id>`); `--json` includes `"builtin"` | `ccp harness list` |
| `ccp harness check [id] [profile]` | Validate plugin(s) (including built-ins and reserved-ID shadow errors) and preview their sync plan without writing | `ccp harness check codex` |
| `ccp harness sync <id> [profile]` | Mirror a profile into a custom harness (default: active profile); opts in to following | `ccp harness sync codex` |
| `ccp harness remove <id>` | Remove ccp-owned copies, links, style carrier and opt out of following | `ccp harness remove codex` |

Design: [custom harness plugins](/decisions/harness-plugins-toml-and-exec.md).

[^hidden-cmds]: Hidden command declarations
