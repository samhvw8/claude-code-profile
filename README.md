<div align="center">

<img src="docs/assets/hero.png" alt="ccp: One hub, six AI coding tools" width="760">

# ccp

**One shared hub of skills, rules, hooks, and accounts synced cleanly across Claude Code, Codex, Antigravity (`agy`), Oh My Pi (`omp`), OpenCode, and Pi.**

[![CI](https://github.com/samhvw8/claude-code-profile/actions/workflows/ci.yml/badge.svg)](https://github.com/samhvw8/claude-code-profile/actions/workflows/ci.yml)
[![Release](https://img.shields.io/badge/release-v0.72.1-E07A5F?style=flat-square&logo=github)](https://github.com/samhvw8/claude-code-profile/releases/tag/v0.72.1)
[![Go](https://img.shields.io/badge/Go-1.27.1-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![Formal Specs](https://img.shields.io/badge/verified-TLA%2B%20%26%20Lean%204-5EC2A7?style=flat-square)](verify/formal/)
![License: MIT](https://img.shields.io/badge/license-MIT-8B9BB4?style=flat-square)

[Demo](#live-demo) · [Install](#install) · [Quick Start](#60-second-quick-start) · [Architecture](#architecture) · [Hook IR](#cross-harness-hook-ir) · [Commands](#command-reference) · [Verification](#formal-verification)

</div>

---

## Live Demo

Recorded inside a clean `linux/arm64` Podman container using `ccp v0.72.1`. It shows migration (`ccp init`), creating a profile with shared hub items (`ccp profile create`, `ccp link`), syncing into Codex and Antigravity (`ccp codex sync`, `ccp agy sync`), pinning the repo (`ccp use`, `ccp which --all`), and translating a Codex `apply_patch` event through the Hook IR (`ccp hook-adapt`).

<div align="center">
  <img src="docs/assets/demo.gif" alt="Live Podman terminal session of ccp v0.72.1 initializing a hub, syncing profiles to Codex and Agy, checking ccp which --all, and running hook-adapt" width="840">
</div>

---

## Capabilities

<table>
  <tr>
    <td width="50%" valign="top">
      <strong>Symlink Hub (<code>~/.ccp/hub/</code>)</strong><br>
      Store skills, rules, hooks, agents, commands, and output styles once. Profiles stay small directories of symlinks backed by <code>profile.toml</code>.
    </td>
    <td width="50%" valign="top">
      <strong>Six Synced Tools</strong><br>
      Mirror any profile into <code>claude</code>, <code>codex</code>, <code>agy</code>, <code>omp</code>, <code>opencode</code>, and <code>pi</code>. Global shims in <code>~/.ccp/bin</code> route plain CLI calls automatically.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <strong>Cross-Harness Hook IR</strong><br>
      Write Claude-format <code>PreToolUse</code> and <code>PostToolUse</code> guard hooks once. <code>ccp hook-adapt</code> translates Codex and Agy events on the fly.
    </td>
    <td width="50%" valign="top">
      <strong>Multi-Account &amp; Quota Pools</strong><br>
      Register isolated accounts, group them in pools, inspect live usage, and pick the healthiest login via <code>--account auto</code>.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <strong>Per-Repo Isolation</strong><br>
      Pin profiles inside <code>mise.toml</code> (<code>CLAUDE_CONFIG_DIR</code>) or launch clean temporary renders with <code>ccp run &lt;profile&gt;</code> without overwriting global state.
    </td>
    <td width="50%" valign="top">
      <strong>Formally Checked Safety</strong><br>
      Locking, isolated renders, ownership-led cleanup on <code>ccp reset</code>, and account selection invariants are proved in TLA+ and Lean 4.
    </td>
  </tr>
</table>

---

## Before vs After

| Workflow | Without `ccp` | With `ccp` |
| --- | --- | --- |
| Editing a shared skill or rule | Update copies across `~/.claude`, `~/.codex`, `~/.gemini/config`, and `~/.omp` | Edit one file in `~/.ccp/hub/`; every linked profile picks it up at once |
| Blocking unsafe edits or secrets | Write separate hook formats per tool or drop guards outside Claude Code | Keep one Claude hook; `ccp hook-adapt` enforces the same policy on Codex and Agy |
| Switching work, OSS, or quota accounts | Re-login or manually overwrite dotfiles and token directories | Pin profiles in `mise.toml` or run `ccp run work --account auto` |

---

## Install

Install with Go 1.27.1+:

```sh
go install github.com/samhvw8/claude-code-profile/cmd/ccp@latest
```

Or manage the binary through [mise](https://mise.jdx.dev):

```sh
mise use -g go:github.com/samhvw8/claude-code-profile/cmd/ccp
```

For reproducible shell routing, put `~/.ccp/bin` ahead of tool binaries on `PATH` (for example with `_.path = ["~/.ccp/bin"]` in `~/.config/mise/config.toml`).

---

## 60-Second Quick Start

```sh
# 1. Migrate existing ~/.claude files into ~/.ccp/hub and create profiles/default
ccp init

# 2. Create a profile linked to shared hub items
ccp profile create work --template default --skills codegraph --rules strict

# 3. Link a hub hook pack and inspect profile health
ccp link work hooks/guard
ccp profile check work

# 4. Sync the profile into other AI coding tools
ccp codex sync work
ccp agy sync work

# 5. Bind this repo to the profile and inspect every tool's status
ccp use work
ccp which --all
```

To run a one-off session without changing repo defaults:

```sh
ccp run work --style terse --account auto -- claude
```

---

## Architecture

<div align="center">
  <img src="docs/assets/architecture.png" alt="ccp hub-and-spoke architecture syncing ~/.ccp/hub and templates through profiles into Claude Code, Codex, Agy, OMP, OpenCode, and Pi" width="820">
</div>

<details>
<summary><strong>Directory layout inside <code>~/.ccp/</code> and synced targets</strong></summary>

```text
~/.ccp/
├── ccp.toml                    # Global config, shim settings, account pools
├── bin/                        # Generated shims: claude, codex, agy, omp, opencode, pi
├── hub/                        # Single source of truth for reusable assets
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
│       └── skills/ -> ~/.ccp/hub/skills/...
├── accounts/                   # Managed account directories and metadata
├── repos/                      # Cloned third-party hub sources (`ccp source`)
└── state/                      # Carrier ledgers tracking ccp-owned sync files per tool
```

</details>

---

## Six Synced Tools

`ccp` tracks every file it writes in state ledgers (`~/.ccp/state/`) so `sync` never overwrites user-owned files silently and `remove` only cleans `ccp`-owned paths.

| Tool | Target Directory | What `ccp` Syncs | CLI Commands |
| --- | --- | --- | --- |
| **Claude Code** | `~/.claude` (symlink) / `CLAUDE_CONFIG_DIR` | Skills, agents, hooks, rules, commands, settings template, output style, shared auth | `ccp profile`, `ccp use`, `ccp run` |
| **Codex** | `~/.codex/` | `skills/`, translated `hooks.json` + `claude-hooks.json`, `AGENTS.md`, `ccp` prompt markers | `ccp codex sync [profile]`, `ccp codex status`, `ccp codex remove` |
| **Antigravity (`agy`)** | `~/.gemini/config/` | `skills/`, `rules/`, filtered `agents/`, `plugins/ccp/` (hooks + MCP + commands), `GEMINI.md` | `ccp agy sync [profile]`, `ccp run -- agy` |
| **Oh My Pi (`omp`)** | `~/.omp/agent/` | `skills/`, `agents/`, `prompts/`, `APPEND_SYSTEM.md`, managed symlinks | `ccp omp sync [profile]`, `ccp omp link`, `ccp omp list` |
| **OpenCode** | `~/.config/opencode/` | `skills/`, `agents/`, `commands/`, `output-style.md`, config instructions | `ccp opencode sync [profile]` |
| **Pi** | `~/.pi/agent/` | `skills/`, `prompts/`, `APPEND_SYSTEM.md`, config instructions | `ccp pi sync [profile]` |

> [!NOTE]
> Setting `custom_agents = false` under `[agy]` in a profile's `profile.toml` disables mirroring `agents/*.md` into `~/.gemini/config/agents/` and injects a `PreToolUse` guard in `ccp hook-adapt` that blocks `define_subagent` and non-built-in `invoke_subagent` calls (keeping built-in `self`, `research`, and `image-generator`).

---

## Cross-Harness Hook IR

Write guard hooks once in Claude Code's JSON format (`PreToolUse` / `PostToolUse`). When syncing to **Codex** or **Antigravity (`agy`)**, `ccp` saves the original spec as `claude-hooks.json` and writes a native wrapper that pipes runtime events through `ccp hook-adapt`.

| Claude Tool | IR Action Category | Codex Native Input Mapped | Agy Native Input Mapped |
| --- | --- | --- | --- |
| `Write` | `Write` | `apply_patch` (`Add File` / `Update File` path extraction) | `write_file`, `write_to_file` |
| `Edit`, `MultiEdit` | `Edit` | `apply_patch` | `edit_file`, `replace_file_content`, `multi_replace_file_content` |
| `Bash` | `Bash` | `Bash` | `run_command`, `manage_task` |
| `WebSearch`, `WebFetch` | `WebSearch` / `WebFetch` | *unhooked hosted tool* | `search_web`, `read_url_content` |
| `Agent`, `Task` | `Agent` | `spawn_agent` | `invoke_subagent` (`define_subagent` guarded) |

**Live Codex translation example (`ccp hook-adapt codex PreToolUse ~/.codex/claude-hooks.json`):**

```sh
printf '{"tool_name":"apply_patch","tool_input":{"command":"*** Add File: .env"}}\n' \
  | ccp hook-adapt codex PreToolUse ~/.codex/claude-hooks.json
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

* **Named accounts & quota pools:** Register accounts with `ccp account add <name> [profile]`, group logins with `ccp account pool <name> <pool>`, switch the active login with `ccp account use <name|auto|auto:<pool>>`, or override per-profile in `profile.toml` using `account`, `account_agy`, and `account_codex`.
* **Automatic quota routing:** Running `ccp run work --account auto -- claude` or `ccp run work --account auto:team -- agy` inspects live usage quotas and launches the least-exhausted account inside an isolated config directory under lock. Add `--or-profile` to fall back if the pool cannot run directly.
* **Cross-tool output styles:** `ccp profile style <name>` updates Claude's active style and mirrors the stripped markdown body cleanly to `GEMINI.md` (`agy`), `APPEND_SYSTEM.md` (`omp` and `pi`), and `output-style.md` (`opencode`). Pass `--style <name|none>` to `ccp run` for one session without mutating the saved profile.

---

## Command Reference

<details>
<summary><strong>Click to expand all commands (<code>ccp --help</code>)</strong></summary>

| Area | Command | Description |
| --- | --- | --- |
| **Lifecycle** | `ccp init` / `ccp reset` / `ccp doctor` | Migrate `~/.claude` to `~/.ccp`, restore original `~/.claude`, or run diagnostics (`--fix`) |
| **Activation** | `ccp use [profile]` | Pin a profile in the current directory's `mise.toml` |
| | `ccp which [--all]` | Show active profile, source, account rule, and shim status across all six tools |
| | `ccp run [<profile>] [--style ...]` | Launch a tool inside an isolated render with optional `--account` routing |
| | `ccp status` | Print current active profile, links, and synced tool status |
| **Profiles** | `ccp profile create <name>` | Create a profile (`--template`, `--from`, `--skills`, `--hooks`, `--rules`, `--commands`, `--empty`) |
| | `ccp profile list \| edit \| delete` | List, add/remove hub items (`--add-*`, `--remove-*`), or delete profiles |
| | `ccp profile check \| fix \| capture \| sync` | Validate symlinks, repair broken links, snapshot standalone files back to hub, or resync settings |
| | `ccp profile style [style\|none]` | Inspect or set the active output style across synced tools |
| **Hub & Sources** | `ccp hub list \| add \| show \| remove \| update` | Manage reusable assets inside `~/.ccp/hub/` |
| | `ccp link <profile> <type/name>` / `unlink` | Link or unlink a specific hub item on a profile |
| | `ccp source add \| find \| install \| list \| update \| remove` | Fetch and install skills, rules, or hooks from external git repositories |
| | `ccp template list \| show \| create \| edit \| delete \| extract` | Manage reusable JSON `settings.json` templates |
| **Accounts** | `ccp account list \| add \| pool \| remove \| use` | Manage multi-account logins, quota pools, and active routing rules |
| **Tool Sync** | `ccp codex sync \| status \| remove` | Mirror, inspect, or remove `ccp`-owned Codex state in `~/.codex/` |
| | `ccp agy sync [profile]` | Mirror profile skills, rules, agents, hooks plugin, and style to `~/.gemini/config/` |
| | `ccp omp sync \| link \| unlink \| list` | Sync or selectively link hub items for Oh My Pi (`~/.omp/agent/`) |
| | `ccp opencode sync [profile]` / `ccp pi sync [profile]` | Mirror profiles to OpenCode and Pi |
| **Hook IR** | `ccp hook-adapt <harness> <event> [hooks-file]` | Translate live Codex or Agy hook JSON events through Claude hook rules |

</details>

---

## Formal Verification

Core concurrency and filesystem cleanup paths are model-checked with TLC (TLA+) and mechanically proved in Lean 4 under [`verify/formal/`](verify/formal/):

* [`verify/formal/ImmutableRenderAndAccount.tla`](verify/formal/ImmutableRenderAndAccount.tla) (and `_Liveness.cfg`) models parallel isolated `ccp run` renders, flock/lockdir races, account cache validation, and stale symlink cleanup.
* [`verify/formal/OwnedSyncAndReset.tla`](verify/formal/OwnedSyncAndReset.tla) (and `_Liveness.cfg`) proves `ccp reset` and harness `remove`/`sync` only delete paths tracked in `ccp` carrier ledgers and never discard unowned user files.
* [`verify/formal/lean/PlanAndPickProofs.lean`](verify/formal/lean/PlanAndPickProofs.lean) proves deterministic quota-tiebreaking, pool filtering, and `--or-profile` fallback safety.
* [`verify/formal/lean/TreeAndIsolationProofs.lean`](verify/formal/lean/TreeAndIsolationProofs.lean) proves copy-tree traversal isolation, symlink loop resistance, and disjoint render-root invariants.

---

## Development & License

Run the full test suite and race checks locally:

```sh
go test -race ./...
```

Cross-platform static binaries and releases are built via `.github/workflows/ci.yml` and `.goreleaser.yaml`.

Licensed under the MIT License.
