<div align="center">

<img src="docs/assets/hero.png" alt="Harness Ordo (hordo): One hub, six unmodified AI coding harnesses" width="760">

# Harness Ordo (`hordo`)

**Management, profile, Hook IR, and multi-account wrapper for unmodified AI coding harnesses: Claude Code, Codex, Antigravity (`agy`), Oh My Pi (`omp`), OpenCode, and Pi.**

[![CI](https://github.com/samhvw8/harness-ordo/actions/workflows/ci.yml/badge.svg)](https://github.com/samhvw8/harness-ordo/actions/workflows/ci.yml)
[![Release](https://img.shields.io/badge/release-v0.73.0-E07A5F?style=flat-square&logo=github)](https://github.com/samhvw8/harness-ordo/releases/tag/v0.73.0)
[![Go](https://img.shields.io/badge/Go-1.27.1-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![Formal Specs](https://img.shields.io/badge/verified-TLA%2B%20%26%20Lean%204-5EC2A7?style=flat-square)](verify/formal/)
![License: MIT](https://img.shields.io/badge/license-MIT-8B9BB4?style=flat-square)

[Demo](#live-demo) · [Install](#install) · [Quick Start](#60-second-quick-start) · [Architecture](#architecture) · [Hook IR](#cross-harness-hook-ir) · [Migrating from ccp](#migrating-from-ccp) · [Commands](#command-reference) · [Verification](#formal-verification)

</div>

---

## Live Demo

Recorded inside a clean `linux/arm64` Podman container using `hordo v0.73.0`. It walks through initialization (`hordo init`), creating a profile from a template (`hordo profile create`, `hordo link`), syncing into Codex and Antigravity (`hordo codex sync`, `hordo agy sync`), pinning the repo (`hordo use`, `hordo which --all`), and translating a Codex `apply_patch` event through the Hook IR (`hordo hook-adapt`).

<div align="center">
  <img src="docs/assets/demo.gif" alt="Live Podman terminal session of hordo v0.73.0 initializing a hub, syncing profiles to Codex and Agy, checking hordo which --all, and running hook-adapt" width="840">
</div>

---

## Capabilities

<table>
  <tr>
    <td width="50%" valign="top">
      <strong>Symlink Hub (<code>~/.hordo/hub/</code>)</strong><br>
      Store skills, rules, hooks, agents, commands, and output styles once. Profiles stay lightweight directories of symlinks backed by <code>profile.toml</code>.
    </td>
    <td width="50%" valign="top">
      <strong>Six Synced Harnesses</strong><br>
      Mirror any profile into <code>claude</code>, <code>codex</code>, <code>agy</code>, <code>omp</code>, <code>opencode</code>, and <code>pi</code>. Global shims in <code>~/.hordo/bin</code> route plain CLI calls automatically.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <strong>Cross-Harness Hook IR</strong><br>
      Write Claude-format <code>PreToolUse</code> and <code>PostToolUse</code> guard hooks once. <code>hordo hook-adapt</code> translates Codex and Agy events on the fly.
    </td>
    <td width="50%" valign="top">
      <strong>Multi-Account &amp; Quota Pools</strong><br>
      Register isolated accounts, group them in pools, inspect live plan usage, and pick the healthiest login via <code>--account auto</code>.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <strong>Per-Repo Isolation</strong><br>
      Pin profiles inside <code>mise.toml</code> (<code>CLAUDE_CONFIG_DIR</code> and <code>HORDO_*_PROFILE</code>) or launch isolated temp renders with <code>hordo run &lt;profile&gt;</code> without overwriting global state.
    </td>
    <td width="50%" valign="top">
      <strong>Formally Checked Safety</strong><br>
      Locking, isolated renders, ownership-led cleanup on <code>hordo reset</code>, and account selection invariants are proved in TLA+ and Lean 4.
    </td>
  </tr>
</table>

---

## Before vs After

| Workflow | Without `hordo` | With `hordo` |
| --- | --- | --- |
| Editing a shared skill or rule | Update copies across `~/.claude`, `~/.codex`, `~/.gemini/config`, and `~/.omp` | Edit one file in `~/.hordo/hub/`; every linked profile picks it up at once |
| Blocking unsafe edits or secrets | Write separate hook formats per tool or drop guards outside Claude Code | Keep one Claude hook; `hordo hook-adapt` enforces the same policy on Codex and Agy |
| Switching work, OSS, or quota accounts | Re-login or manually overwrite dotfiles and token directories | Pin profiles in `mise.toml` or run `hordo run work --account auto` |

---

## Install

Install with Go 1.27.1+:

```sh
go install github.com/samhvw8/harness-ordo/cmd/hordo@latest
```

Or manage the binary through [mise](https://mise.jdx.dev):

```sh
mise use -g go:github.com/samhvw8/harness-ordo/cmd/hordo
```

For automatic routing across plain binaries, put `~/.hordo/bin` ahead of tool binaries on `PATH` (for example with `_.path = ["~/.hordo/bin"]` in `~/.config/mise/config.toml`).

---

## 60-Second Quick Start

```sh
# 1. Migrate existing ~/.claude files into ~/.hordo/hub and create profiles/default
hordo init

# 2. Create a profile linked to shared hub items
hordo profile create work --template default --skills codegraph --rules strict

# 3. Link a hub hook pack and reconcile profile links
hordo link work hooks/guard
hordo profile fix work

# 4. Sync the profile into other AI coding harnesses
hordo codex sync work
hordo agy sync work

# 5. Bind this repo to the profile and inspect every harness's status
hordo use work
hordo which --all
```

To run a one-off session without changing repo defaults:

```sh
hordo run work --style terse --account auto -- claude
```

---

## Architecture

<div align="center">
  <img src="docs/assets/architecture.png" alt="hordo hub-and-spoke architecture syncing ~/.hordo/hub and templates through profiles into Claude Code, Codex, Agy, OMP, OpenCode, and Pi" width="820">
</div>

<details>
<summary><strong>Directory layout inside <code>~/.hordo/</code> and synced targets</strong></summary>

```text
~/.hordo/
├── hordo.toml                  # Global config, shim settings, account pools
├── hordo.lock                  # Source pin lockfile
├── bin/                        # Generated shims: claude, codex, agy, omp, opencode, pi
├── hub/                        # Single source of truth for reusable items
│   ├── skills/
│   ├── agents/
│   ├── hooks/
│   ├── rules/
│   ├── commands/
│   ├── plugins/
│   └── output-styles/
├── templates/                  # JSON settings templates (default, work, ...)
├── profiles/
│   ├── shared/                 # Auth, history, and shared session state
│   ├── default/                # Initialized from original ~/.claude
│   └── work/
│       ├── profile.toml        # Manifest v3: template, hub links, account bindings, [agy]
│       ├── settings.json       # Composed from template
│       └── skills/ -> ~/.hordo/hub/skills/...
├── accounts/                   # Managed account directories and metadata
├── repos/                      # Cloned third-party hub sources (`hordo source`)
└── state/                      # Carrier ledgers tracking hordo-owned sync files per harness
```

</details>

---

## Six Synced Harnesses

`hordo` tracks every file it writes in state ledgers (`~/.hordo/state/`) so `sync` never overwrites user-owned files silently and `remove` only cleans `hordo`-owned paths.

| Harness | Target Directory | What `hordo` Syncs | CLI Commands |
| --- | --- | --- | --- |
| **Claude Code** | `~/.claude` (symlink) / `CLAUDE_CONFIG_DIR` | Skills, agents, hooks, rules, commands, settings template, output style, shared auth | `hordo profile`, `hordo use`, `hordo run` |
| **Codex** | `~/.codex/` | `AGENTS.md`, `skills/`, `prompts/`, `agents/` (`<name>.toml`), translated `hooks.json` + `claude-hooks.json` | `hordo codex sync [profile]`, `hordo codex status`, `hordo codex remove` |
| **Antigravity (`agy`)** | `~/.gemini/config/` | `AGENTS.md`, `GEMINI.md`, `rules/`, filtered `agents/`, `skills/`, `plugins/hordo/` (hooks + MCP + commands) | `hordo agy sync [profile]`, `hordo run -- agy` |
| **Oh My Pi (`omp`)** | `~/.omp/agent/` | `skills/`, `agents/`, `commands/`, `AGENTS.md`, `RULES.md`, `APPEND_SYSTEM.md` | `hordo omp sync [profile]`, `hordo omp link`, `hordo omp list`, `hordo omp unlink` |
| **OpenCode** | `~/.config/opencode/` | `agent/`, `command/`, `output-style.md` (reads `~/.claude/CLAUDE.md` and `skills/`) | `hordo opencode sync [profile]` |
| **Pi** | `~/.pi/agent/` | Merged `AGENTS.md`, `skills/`, `prompts/`, `APPEND_SYSTEM.md` | `hordo pi sync [profile]`, `hordo pi remove` |

> [!NOTE]
> Setting `custom_agents = false` under `[agy]` in a profile's `profile.toml` disables mirroring `agents/*.md` into `~/.gemini/config/agents/` and injects a `PreToolUse` guard in `hordo hook-adapt` that blocks `define_subagent` and non-built-in `invoke_subagent` calls (keeping built-in `self`, `research`, and `image-generator`).

---

## Cross-Harness Hook IR

Write guard hooks once in Claude Code's JSON format (`PreToolUse` / `PostToolUse`). When syncing to **Codex** or **Antigravity (`agy`)**, `hordo` saves the original spec as `claude-hooks.json` and writes a native wrapper that pipes runtime events through `hordo hook-adapt`.

| Claude Tool | IR Action Category | Codex Native Input Mapped | Agy Native Input Mapped |
| --- | --- | --- | --- |
| `Write` | `Write` | `apply_patch` (`*** Add File:` path extraction) | `write_file`, `write_to_file` |
| `Edit`, `MultiEdit` | `Edit` / `MultiEdit` | `apply_patch` (`*** Update File:` / `*** Delete File:` / `*** Move to:`) | `edit_file`, `replace_file_content`, `multi_replace_file_content` |
| `Bash` | `Bash` | `Bash` | `run_command`, `manage_task` |
| `Read` | `Read` | *pass-through* | `read_file`, `view_file` |
| `Grep`, `Glob`, `LS` | `Grep` / `Glob` / `LS` | *pass-through* | `grep_search`, `find_by_name`, `list_dir` |
| `WebSearch`, `WebFetch` | `WebSearch` / `WebFetch` | *unhooked hosted tool* | `search_web`, `read_url_content` |
| `Agent`, `Task` | `Agent` / `Task` | `spawn_agent` | `invoke_subagent` (`define_subagent` guarded) |
| `mcp__<server>__<tool>` | `mcp__<server>__<tool>` | `mcp__<server>__<tool>` | `call_mcp_tool` |

**Live Codex translation example (`hordo hook-adapt codex PreToolUse ~/.codex/claude-hooks.json`):**

```sh
printf '{"tool_name":"apply_patch","tool_input":{"command":"*** Add File: .env"}}\n' \
  | hordo hook-adapt codex PreToolUse ~/.codex/claude-hooks.json
```

```json
{
  "hookSpecificOutput": {
    "additionalContext": "Use env.example instead of .env",
    "hookEventName": "PreToolUse",
    "permissionDecision": "deny",
    "permissionDecisionReason": "Protected .env file"
  }
}
```

The IR evaluates your original Claude hook matcher against `Write` (extracted from `*** Add File: .env`), runs the matching hook command, and translates `deny` reasons and `additionalContext` back into the caller's native JSON format.

---

## Accounts, Pools, and Styles

* **Named accounts & quota pools:** Register accounts with `hordo account add <name> [profile]`, group logins with `hordo account pool <name> <pool>`, switch the active login with `hordo account use <name|auto|auto:<pool>>`, or override per-profile in `profile.toml` using `account`, `account_agy`, and `account_codex`.
* **Automatic quota routing:** Running `hordo run work --account auto -- claude` or `hordo run work --account auto:team -- agy` inspects live usage quotas and launches the least-exhausted account inside an isolated config directory under lock. Add `--or-profile` to fall back if the pool cannot run directly.
* **Cross-tool output styles:** `hordo profile style <name>` updates Claude's active style and mirrors the stripped markdown body cleanly to `GEMINI.md` (`agy`), `APPEND_SYSTEM.md` (`omp` and `pi`), and `output-style.md` (`opencode`). Pass `--style <name|none>` to `hordo run` for one session without mutating the saved profile.

---

## Migrating from `ccp`

Existing `~/.ccp` setups upgrade cleanly in place. Preview the plan first, then apply it:

```sh
hordo migrate --dry-run
hordo migrate
```

`hordo migrate` is idempotent and safe to run multiple times:

* Moves `~/.ccp` to `~/.hordo`, renames `ccp.toml` / `ccp.lock` to `hordo.toml` / `hordo.lock`, and repoints `~/.claude` and profile symlinks.
* Renames `~/.gemini/antigravity-cli-ccp-*` directories, cleans legacy `ccp`-owned plugin files under `~/.gemini/config/plugins/ccp/`, and leaves your own files untouched.
* Re-syncs opted-in harnesses (`codex`, `agy`, `omp`, `opencode`, `pi`) so generated hooks call `hordo hook-adapt`.
* Rewrites `/.ccp/` paths and `CCP_*` variables in the current project's `mise.toml` and installs up-to-date shims in `~/.hordo/bin`.

---

## Command Reference

<details>
<summary><strong>Click to expand all commands (<code>hordo --help</code>)</strong></summary>

| Area | Command | Description |
| --- | --- | --- |
| **Lifecycle** | `hordo init` / `hordo migrate` / `hordo reset` | Initialize `~/.hordo` from `~/.claude`, upgrade legacy `~/.ccp`, or restore original `~/.claude` |
| | `hordo doctor` / `hordo bootstrap` | Diagnose and repair common issues (`--fix`, `--probe`, `--verify-omp`), or sync sources on a new machine |
| **Activation** | `hordo use [profile]` | Pin a profile (or per-harness override via `--harness`) in `mise.toml`, or update global `~/.claude` (`-g`) |
| | `hordo which [--all]` | Show active profile, source, account rule, and shim status across all six harnesses |
| | `hordo run [<profile>] [--style ...]` | Launch a harness inside an isolated render with optional `--account` routing |
| | `hordo status` | Print current active profile, hub counts, profile health, and account usage |
| **Profiles** | `hordo profile create <name>` | Create a profile (`--template`, `--from`, `--skills`, `--hooks`, `--rules`, `--commands`, `--empty`) |
| | `hordo profile list \| edit \| delete` | List, add/remove hub items (`--add-*`, `--remove-*`), or delete profiles |
| | `hordo profile fix \| capture \| sync` | Reconcile symlinks against `profile.toml`, snapshot settings fragments, or resync settings |
| | `hordo profile style [style\|none]` | Inspect or set the active output style across synced harnesses |
| **Hub & Sources** | `hordo hub list \| add \| show \| remove \| update` | Manage reusable assets inside `~/.hordo/hub/` |
| | `hordo link <profile> <type/name>` / `unlink` | Link or unlink a specific hub item on a profile |
| | `hordo source add \| find \| install \| list \| update \| remove` | Fetch and manage external repositories (`hordo find`, `hordo install` shortcuts included) |
| | `hordo template list \| show \| create \| edit \| delete \| extract` | Manage reusable JSON `settings.json` templates |
| **Accounts** | `hordo account list \| add \| pool \| remove \| use` | Manage multi-account logins, quota pools, and active routing rules |
| **Harness Sync** | `hordo codex sync \| status \| remove` | Mirror, inspect, or remove `hordo`-owned Codex state in `~/.codex/` |
| | `hordo agy sync [profile]` | Mirror profile skills, rules, agents, hooks plugin, and style to `~/.gemini/config/` |
| | `hordo omp sync \| link \| unlink \| list` | Sync or selectively link hub items for Oh My Pi (`~/.omp/agent/`) |
| | `hordo opencode sync [profile]` | Mirror profile agents, commands, and output style to `~/.config/opencode/` |
| | `hordo pi sync [profile]` / `hordo pi remove` | Mirror a profile to Pi (`~/.pi/agent/`) or remove `hordo`-owned files |
| **Hook IR** | `hordo hook-adapt <harness> <event> [hooks-file]` | Translate live Codex or Agy hook JSON events through Claude hook rules |

</details>

---

## Formal Verification

Core concurrency and filesystem cleanup paths are model-checked with TLC (TLA+) and mechanically proved in Lean 4 under [`verify/formal/`](verify/formal/):

* [`verify/formal/ImmutableRenderAndAccount.tla`](verify/formal/ImmutableRenderAndAccount.tla) (and `_Liveness.cfg`) models parallel isolated `hordo run` renders, flock/lockdir races, account cache validation, and stale symlink cleanup.
* [`verify/formal/OwnedSyncAndReset.tla`](verify/formal/OwnedSyncAndReset.tla) (and `_Liveness.cfg`) proves `hordo reset` and harness `remove`/`sync` only delete paths tracked in `hordo` carrier ledgers and never discard unowned user files.
* [`verify/formal/lean/PlanAndPickProofs.lean`](verify/formal/lean/PlanAndPickProofs.lean) proves deterministic quota-tiebreaking, pool filtering, and `--or-profile` fallback safety.
* [`verify/formal/lean/TreeAndIsolationProofs.lean`](verify/formal/lean/TreeAndIsolationProofs.lean) proves copy-tree traversal isolation, symlink loop resistance, and disjoint render-root invariants.

---

## Development & License

Run the full test suite and race checks locally:

```sh
go test -race ./...
```

Cross-platform static binaries and releases are built via `.github/workflows/ci.yml` and `.goreleaser.yaml`.

### MIT License

Copyright (c) 2026 samhv

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
