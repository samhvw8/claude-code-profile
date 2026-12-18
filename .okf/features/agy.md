---
type: Feature
title: "agy (Antigravity CLI) integration"
description: "Mirroring a profile into Antigravity CLI's ~/.gemini/config: context link, GEMINI.md style, converted rules and agents, skill links, hooks, commands and MCP servers in a ccp plugin, agy 1.5.27 usage/probe/rule upgrades, ownership, and following."
resource: internal/profile/agy.go
covers:
  - internal/profile/agy.go
  - internal/profile/agy_plugin.go
  - internal/hookadapt/agy.go
  - internal/accountusage/accountusage.go
tags: [feature, integration, agy]
generated: { by: google-antigravity/gemini-4-neon, at: 2026-12-09T15:00:00Z }
sources:
  - id: agy-loader-tests
    resource: "Hands-on tests of agy v1.5.6's global config loading (orchestrator session, 2026-11-12)"
    title: agy v1.5.6 config behavior, tested by hand
---

# What reaches agy, and how

agy reads none of `~/.claude`, so `ccp agy sync` sets everything up in `~/.gemini/config/`
([why each part takes the form it does](/decisions/agy-copies-links-and-gemini-md.md)):[^agy-loader-tests]

| Profile part | agy file | Form |
|--------------|----------|------|
| `CLAUDE.md` | `AGENTS.md` | Link to `<profile>/CLAUDE.md`; agy loads it always-on with no frontmatter |
| Output style | `GEMINI.md` | The selected style's body, owned through the [carrier ledger](/features/output-styles.md); removed when no style is selected |
| Rules | `rules/<name>.md` | Converted copy (below) |
| Agents | `agents/<name>.md` | Converted copy (below) |
| Skills | `skills/<name>` | Link to the hub item behind the profile's skill (bundle members resolve inside their bundle, as for omp) |
| Hooks | `plugins/ccp/claude-hooks.json`, `plugins/ccp/hooks.json` | The hooks unchanged, in Claude Code's format; agy's `hooks.json` starts `ccp hook-adapt`, which translates payload and answer (below) |
| Commands (local) | `plugins/ccp/skills/<name>/SKILL.md` | Converted copy: a skill agy runs on `/ccp:<name>` |
| Commands (from source) | `plugins/<source>/skills/<name>/SKILL.md` | Converted copy in a per-source plugin (`plugins/<source>/plugin.json`): a skill agy runs on `/<source>:<name>` |
| Style switcher | `plugins/ccp/skills/output-style/SKILL.md` | Generated skill when the profile links output styles (unless a skill or command named `output-style` already exists); runs `ccp profile style` |
| `mcp.json` | `plugins/ccp/mcp_config.json` | Converted copy, mode 0600: only the servers agy does not already have; agy names them `ccp_<server>` |

`AGENTS.md` follows omp's rules: only a link resolving into `~/.ccp` is replaced; a real file or a
foreign link is reported as occupied; ccp's link is removed when the profile has no `CLAUDE.md`.

# Rule conversion

agy loads a file in `rules/` only with `trigger` frontmatter, so a link to a Claude rule would be
ignored. The body is kept; the frontmatter becomes:

| Claude Code rule | agy rule |
|------------------|----------|
| `paths:` (string or list) | `trigger: glob` and `globs:` — one comma-separated string; brace sets expanded (`**/*.{ts,tsx}` → `**/*.ts, **/*.tsx`); relative globs prefixed with `**/` because agy matches absolute paths |
| `alwaysApply: false` + non-empty `description` (no `paths:`) | `trigger: model_decision`, keeping `description` |
| anything else | `trigger: always_on`, as Claude Code loads it |
| `description` | kept |
| `alwaysApply`, other keys | dropped (after inspecting `alwaysApply: false`) |

agy truncates a rule file at 24,000 bytes; a larger rule is still written and reported. `ccp agy sync` also warns when total active always-on context exceeds `20,000` tokens (`agyRulesTokenBudget`).

# Agent conversion

| Claude Code field | agy output |
|-------------------|------------|
| `name` | kept, else the file stem; a built-in agy name (`self`, `browser`, `research`, `deepagent`, `review-agent`) gets a `claude-` prefix. The file is `agents/<name>.md` |
| `description` | kept; an agent without one is skipped and reported |
| — | `subagent: true`, `mainAgent: false` |
| `tools` (comma string or list) | mapped and deduplicated: Read/Glob/Grep/LS/NotebookRead → `read_file`; Edit/MultiEdit/NotebookEdit → `edit_file`; Write → `write_file`; Bash/BashOutput/KillShell → `run_command` + `manage_task`; WebSearch/WebFetch → `search_web`; AskUserQuestion → `ask_question`; Task/Agent → `invoke_subagent`; TodoWrite, Skill, `mcp__*` dropped — agy adds MCP and messaging tools to every agent |
| no `tools` | all eight mapped agy tools, minus those a bare-name `disallowedTools` entry removes (`Read`, `Edit`, `Write`, `Bash`, `AskUserQuestion`, `Task`/`Agent`, and `search_web` only when both `WebSearch` and `WebFetch` are disallowed). `Bash(rm:*)` narrows a tool and removes nothing |
| `model` | `haiku` → `flash`, `opus` → `pro`; native `flash`, `flash_lite`, `pro`, `inherit` pass through unchanged; anything else omitted |
| `color`, `effort`, `maxTurns`, others | dropped |

`tools` is always written, even as `[]`: an agy agent without the field gets a small read-only
default instead of what the Claude agent had. Frontmatter that is not valid YAML (prose
descriptions) is read line by line, as for omp.

Setting `[agy] custom_agents = false` in `profile.toml` skips mirroring `agents/*.md` into agy
(and prunes ccp-owned copies) in both `ccp agy sync` and isolated `ccp run` renders.

# Hooks, commands and MCP servers: ccp plugins

agy loads every folder under `plugins/` with no install step and prefixes its skills as
`/<plugin>:<name>`. `ccp` owns `plugins/ccp/` (hooks, MCP servers, local commands and
`output-style`) plus one `plugins/<source>/` folder per command source, and never writes the
user's `hooks.json`, `mcp_config.json`, or pre-existing user plugins
([decision, event and tool mapping](/decisions/agy-hooks-commands-plugin.md)).

- `ccp hook-adapt agy <event> <claude-hooks.json>` (hidden) reads agy's payload, runs the matching
  Claude Code hooks with the payload they expect (`tool_name`, `tool_input`, `prompt`, `cwd`,
  `stop_hook_active` from `continuationActive || executionNum > 0`, plus `harness: "agy"`), and prints their merged answer in agy's 1.5.27 format (`PreToolUse` `"allow"` + `updatedInput` → `overwrite`).
- Context from a tool hook waits in `~/.ccp/state/agy-hooks/<conversationId>.ctx` until the next
  model call.
- Not ported, and named in the report: hooks on an event agy lacks (`SubagentStop`), a hook whose
  script the user's own `hooks.json` already names, a command with the name of a profile skill.
- Source-installed commands resolve their plugin name from an enclosing `plugin.json` /
  `.claude-plugin/plugin.json` inside `sources/` or fall back to the sanitized repo name. If
  `plugins/<source>/` already exists outside ccp's `agy.json` state, ccp leaves it untouched,
  notes it, and places its commands in `plugins/ccp/`.
- A command's `argument-hint` and `$ARGUMENTS` get one explaining line each; `allowed-tools` is
  dropped; links relative to the command file become absolute.
- MCP servers: `url` becomes `serverUrl`; `headers`, `command`, `args`, `env` are kept. Server names
  must match `^[A-Za-z0-9_-]+$` and fit within agy's 64-character `mcp_ccp_<name>_` tool-prefix limit
  (servers at or above 48 chars emit a warning; `>= 64` or invalid names are skipped and reported). Not
  ported, and named in the report: a server whose name is in the user's own `mcp_config.json` or
  in another plugin, and a server that uses `${VAR}`.
- `ccp hook-adapt agy block-custom-agents` (hidden) is registered under `ccp-no-custom-agents` in
  `plugins/ccp/hooks.json` when `profile.toml` sets `[agy] custom_agents = false`, denying
  `define_subagent` and any non-built-in `invoke_subagent` `TypeName` (`self`, `research`,
  `image-generator` stay allowed) fail-closed.
- `ccp doctor --probe agy` checks `VerifyAgyHelpContract` and runs `agy plugin validate <dir> --json`
  (`CCP_BYPASS=1`) on rendered plugins.
- When a plugin folder has nothing left to carry, ccp removes it cleanly without removing `plugins/`.

# Ownership and safety

Copies are recorded with their hash in `~/.ccp/state/agy.json` and handled exactly like
[opencode's](/features/opencode.md): only ccp's unedited copies are replaced or removed; others are
reported as edited or occupied. Links are ccp's when they resolve into `~/.ccp`; ccp prunes its
skill links the profile no longer has and leaves hand-made entries alone. A skill whose `SKILL.md`
has no `description` is skipped, since agy requires one.

If `rules/`, `agents/`, `skills/` or `plugins/` is itself a symlink or not a directory, ccp does not write
through it: that part is refused with "remove the `<x>` link first", its recorded copies are kept,
and the rest of the sync runs. `ccp reset` removes ccp's skill and `AGENTS.md` links (they would
dangle) and `GEMINI.md` through the carrier ledger.

# Following the profile

The first `ccp agy sync` opts in (the state file exists). After that `followHarnesses` re-syncs agy
alongside opencode and pi on `ccp use -g`, link/unlink, `profile edit`/`profile sync` of the active
profile, hub-changing commands, and `ccp bootstrap`. `ccp agy` is hidden
([command surface](/decisions/command-surface.md)).

For per-session multi-profile runs, `ccp run [<profile>] [--style <name|none>] [--account <name>] -- agy`
reuses `~/.gemini/config` when it already mirrors the target profile (with an up-to-date
`GEMINI.md` and no `--style` override), and otherwise renders an isolated folder under
`~/.ccp/state/render/agy/<key>/` (with allowlisted symlinks to user `mcp_config.json`, `hooks.json`,
`hooks/`, and plugins not managed by `ccp` in `agy.json`) and passes `--gemini_dir=<render>` plus a relative `--app_data_dir`
back to the main or account data directory
([harness profile management](/decisions/harness-profile-management.md)).

# Multi-account support (`--harness agy`)

`ccp account add <name> --harness agy` creates an unbound account with
`harness = "agy"` in `.ccp-account.toml` (`~/.ccp/accounts/<name>/`, no symlinks, no profile binding) and an isolated
agy data folder `~/.gemini/antigravity-cli-ccp-<name>/`. `ccp run --account <name>` (or
`ccp run [<profile>] --account auto -- agy`, or `--account auto` with no command when every candidate account is agy) runs `agy`, with any flags given after `--` (`ccp run --account <name> -- --model <m>`), with `--app_data_dir=antigravity-cli-ccp-<name>`
and `SSH_CLIENT="ccp 0 0"` plus `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` (on any profile, or profileless when none is active) so `agy` uses file-based token storage instead of the shared Keychain,
passes `--settings=~/.ccp/state/agy-settings/<name>.json` (main settings plus the account's extra list
items in `permissions.{allow,deny,ask}` and `trustedWorkspaces`; ccp never writes agy's own
`settings.json`), and sets `CLAUDE_CONFIG_DIR` when running on a profile. When no profile is
active and none is named, `ccp run` launches directly with `--app_data_dir` and `--settings` (no
`--gemini_dir`). When a profile is given and `~/.gemini/config`
already holds the requested profile and its `GEMINI.md` matches (and no `--style` override is
given), `ccp run` launches against `~/.gemini/config` directly; otherwise it renders an isolated
`--gemini_dir` under `~/.ccp/state/render/agy/<key>/` and passes a relative `--app_data_dir` so
the account's login and history stay in `~/.gemini/antigravity-cli-ccp-<name>/`. Since
2026-12-09 (agy 1.5.27), `ccp` reads live agy quota through the official `agy [--app_data_dir=...] usage --json`
subcommand (cached in `.ccp-usage.json`), reports plain un-managed `agy` under `Other logins`, and
ranks `--account auto` / `auto:<pool>` by lowest quota utilization first (falling back to LRU when
usage fails). `ccp account use [<name>|auto|auto:<pool>] [-g|--profile <p>] --harness agy` persists
`[account_rules]` in `ccp.toml` (for `-g`) or `account_agy` in `profile.toml`, and installs the `~/.ccp/bin/agy` shim. Rationale and limits:
[agy accounts decision](/decisions/agy-accounts-file-token-mode.md).

[^agy-loader-tests]: agy v1.5.6 loads `AGENTS.md`/`GEMINI.md` always-on without frontmatter, `rules/*.md` only with `trigger` frontmatter, `skills/<name>/SKILL.md` with a non-empty description, and `agents/<name>.md` with `name`, `description`, `tools`, `subagent`, `mainAgent`, `model`.
