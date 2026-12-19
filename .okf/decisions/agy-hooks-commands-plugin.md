---
type: Decision
title: "agy: hooks, commands and MCP servers travel in a plugin hordo owns"
description: "hordo agy sync writes plugins/hordo/ for hooks, MCP servers, local commands and output-style, and plugins/<source>/ for source-installed commands so agy prefixes them as /<source>:<name>."
tags: [decision, agy, integration, hooks]
decided: 2026-11-29
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: agy-hook-probe
    resource: "Live probes of agy 1.5.19 hooks, plugins and skills in a scratch --gemini_dir (2026-11-29)"
    title: agy 1.5.19 hook and plugin behavior, tested by hand
  - id: agy-hooks-doc
    resource: https://antigravity.google/docs/hooks/
    title: Antigravity docs, Hooks
  - id: agy-plugins-doc
    resource: https://antigravity.google/docs/build-plugins/
    title: Antigravity docs, Build plugins
---

# Decision

`hordo agy sync` ports a profile's hooks, commands and MCP servers into agy through plugin folders that
hordo owns under `~/.gemini/config/plugins/`. Hooks, MCP servers, local/unowned commands and the
generated `output-style` skill go into `plugins/hordo/`; commands installed from a source go into
per-source plugins `plugins/<source>/` so agy names them `/<source>:<name>` instead of `/hordo:<name>`.
This replaces the "hooks and commands are not mirrored" point of
[agy: converted copies, skill links, GEMINI.md](/decisions/agy-copies-links-and-gemini-md.md); the
rest of that decision stands. Requested by the user on 2026-11-29 (per-source split added 2026-12-09).

| File in `plugins/<plugin>/` | Content |
|-----------------------------|---------|
| `hordo/plugin.json` | Name `hordo`; agy loads each folder under `plugins/` with no install step[^agy-hook-probe] |
| `hordo/claude-hooks.json` | The profile's hooks in Claude Code's own format, as `GenerateSettingsHooks` resolves them for `settings.json` |
| `hordo/hooks.json` | One agy handler for each event the hooks need; each only starts `hordo hook-adapt agy <event> <claude-hooks.json>` |
| `hordo/skills/<command>/SKILL.md` | Local/unowned commands, `output-style`, and commands whose source plugin collides with a user plugin; invoked as `/hordo:<name>` |
| `<source>/plugin.json` | Name `<source>` from the enclosing source manifest (`plugin.json` / `.claude-plugin/plugin.json`) or sanitized repo name |
| `<source>/skills/<command>/SKILL.md` | Source-installed commands; agy prefixes them with the source plugin name (`/<source>:<name>`) |
| `hordo/mcp_config.json` | The servers of the profile's `mcp.json` that agy does not already have, in agy's format, mode 0600 |

# The shared form is Claude Code's hook contract

No new hub item type and no new file format. Hub hooks are already written against Claude Code's
contract (stdin payload, exit codes, stdout JSON), and `GenerateSettingsHooks` already resolves them
to event, matcher, command and timeout. That is the intermediate form. A harness gets an adapter
that translates its payload into Claude Code's and the hook's answer back
(`internal/hookadapt`). Hook scripts are not changed and not copied.

| Claude Code | agy 1.5.19 | Translation |
|-------------|------------|-------------|
| `SessionStart` | `SessionStart` | `source: startup`; context becomes an injected system message |
| `UserPromptSubmit` | `PreInvocation` with `invocationNum` 0 | `invocationNum` starts at 0 on each user turn and goes up inside it, also after a Stop hook continues[^agy-hook-probe]; `prompt` is `lastUserInput`; a block ends the turn with an error message |
| `PreToolUse` | `PreToolUse` | Tool name and arguments mapped (below); `allow` → `allow` (`auto_approve` replaced in agy 1.5.27), `ask` → `ask`, `deny` or exit 2 → `deny`; `updatedInput` → `overwrite` via `AgyOutputForTool` |
| `PostToolUse` | `PostToolUse` | agy takes no answer; context is held (below) |
| `Stop` | `Stop` | `decision: block` or exit 2 → `decision: continue` with the reason; `stop_hook_active` is `continuationActive \|\| executionNum > 0` |
| `SubagentStop`, others | none | Reported as not ported |

Tool names: `run_command` → `Bash`, `grep_search` → `Grep`, `view_file` and `read_file` → `Read`,
`write_to_file` and `write_file` → `Write`, `replace_file_content`, `multi_replace_file_content` and `edit_file` →
`Edit`, `find_by_name` → `Glob`, `list_dir` → `LS`, `manage_task` → `Bash`, `search_web` → `WebSearch`,
`read_url_content` → `WebFetch`, `invoke_subagent` → `Task`, `call_mcp_tool` →
`mcp__<server>__<tool>`, with the keys of its `Arguments` object lifted into `tool_input` (updated in
2026-12-09 for agy 1.5.27 tool names and `updatedInput` → `overwrite`).[^agy-hooks-doc] agy's own argument keys are kept and Claude Code's are
added beside them (`command`, `pattern`, `path`, `file_path`, ...). The adapter applies each hook's
Claude Code matcher itself; the agy matcher is only the translated union, or empty when one cannot
be translated.

# Why each choice

- **A plugin, not `hooks.json`.** `~/.gemini/config/hooks.json` and `mcp_config.json` are the
  user's files. A plugin folder is a separate input agy reads, so hordo writes only files it owns
  and removes the folder when the profile has nothing to carry.
- **One adapter handler per event, hooks in a side file.** The adapter runs the matching hooks at
  the same time, as Claude Code does, and merges their answers. agy's `hooks.json` then holds no
  quoted hook commands and does not change when a hook's command changes.
- **Tool-hook context waits for the next model call.** agy's tool events cannot add context: a
  `reason` on an allowed `PreToolUse` does not reach the model.[^agy-hook-probe] The adapter
  appends it to `~/.hordo/state/agy-hooks/<conversationId>.ctx`, and the `PreInvocation` handler
  injects and deletes it. So `PreInvocation` is registered whenever a tool hook exists.
- **agy's transcript does not pass as Claude Code's.** `transcript_path` is empty and agy's path
  is in `agy_transcript_path`: the formats differ, and a hook that parses the wrong one would
  judge wrongly. The payload also carries `harness: "agy"`, and the hook's environment
  `HORDO_HARNESS=agy`, so a hook can act differently or do nothing.
- **A hook the user ported by hand is not ported twice.** When the user's own `hooks.json` names
  the script file a hook runs, that hook is left out and reported.
- **Commands are plain skills split by source plugin.** Claude Code also lets the model run a
  command, so `disable-model-invocation` is not set. Links relative to the command file become
  absolute, because the skill lives elsewhere. A command with the name of a profile skill is
  reported and not ported. Because agy exposes plugin skills as `/<plugin>:<name>` (seen in TUI
  autocomplete), source-installed commands are grouped under `plugins/<source>/` (resolved from
  `hordo.toml` `installed` entries or `sources/<id>/` symlinks, honoring an enclosing plugin
  manifest's `name`) so users see `/diagram-design:import-mermaid` instead of `/hordo:import-mermaid`.
  If a folder under `plugins/<source>/` already exists without any recorded hordo files in `agy.json`,
  hordo leaves the user's plugin untouched, notes it, and falls back to `plugins/hordo/`. Per-session
  renders (`render_agy.go`) skip all hordo-managed plugins recorded in `agy.json` when allowlisting
  user plugins into the render directory.
- **The adapter is named by a stable path.** A `hordo` on `PATH` that is the running binary is
  written by its `PATH` location (a version manager's `latest` link); otherwise the running
  binary's path.

# MCP servers

The profile's [`mcp.json`](/decisions/profile-mcp-file.md) reaches Claude Code through
`--mcp-config`. For agy, hordo converts each server: `url` becomes `serverUrl`, `headers`,
`command`, `args` and `env` are kept, `type` is dropped. agy names a plugin's server
`hordo_<server>`.[^agy-plugins-doc]

- **A server agy already has is not ported.** A name in the user's own `mcp_config.json` or in
  another plugin's is left out and reported; otherwise the server would run twice. To move a
  server to hordo, the user removes it from their own list.
- **The file is mode 0600.** `mcp.json` can hold tokens in `headers` and `env`, and the plugin file
  is a second copy of them (`copyMode` in `syncCopies`; a wider mode is narrowed on the next sync).
- **A server that uses `${VAR}` is not ported.** Claude Code fills it from the environment; in an
  agy plugin the same text asks the user for a value.[^agy-plugins-doc]
- **Server names follow agy's identifier and 64-character prefix limits (2026-12-09).** Non-matching
  names (`^[A-Za-z0-9_-]+$`) or `len("mcp_hordo_" + name + "_") >= 64` are skipped and reported; length
  `>= 48` warns in sync notes. `hordo doctor --probe agy` runs `agy plugin validate <dir> --json`.

# Verified

On agy 1.5.19, in a scratch `--gemini_dir`, with the `default` profile's real hooks unchanged: the
`codegraph-remind` `PreToolUse` context reached the model on the next call, the two
`UserPromptSubmit` reminders and the `okf-docs` `SessionStart` context arrived, and the two Stop
hooks made the run continue once. A hook command that exits non-zero does not stop agy.[^agy-hook-probe]
For MCP: against a stub of the user's list, 5 of the profile's 7 servers were left out and 2 were
ported; `agy plugin validate --strict` passed ("mcpServers 2"), and the model saw `ccp_cua-driver`.

On Linux (2026-11-29): `go test ./...`, a sync and every hook event, fed agy's payloads, passed in a
podman container (arm64) and on an Ubuntu 26.04 machine (x86_64). On that machine agy 1.5.20 listed
the plugin as enabled and validated it, and a signed-in `-p` run got the `SessionStart` context. A
probe hook there showed that `call_mcp_tool` sends `ServerName`, `ToolName` and `Arguments` (an
object), and `run_command` sends `CommandLine`.

# Known limits

- Not tested: a multi-turn interactive session (only `-p` and `--conversation` runs), running
  `/<plugin>:<name>` end-to-end inside an interactive TUI turn (autocomplete shows `/<plugin>:<name>`;
  in `-p` mode the slash is not expanded).
- `PostToolUse` context arrives one model call later than in Claude Code.
- A hook written for Claude Code only (one that reads the transcript, or states a Claude Code
  mode) runs in agy too. It must check `harness` itself.
- A ported server that needs OAuth (a `serverUrl` with no headers) shows only after the user
  signs in inside agy. Not tested.
- A tool of a ported server is `ccp_<server>` in agy, so a rule that names the server for
  `call_mcp_tool` must use that name.

[^agy-hook-probe]: agy 1.5.19: a folder dropped under `config/plugins/` shows in `agy plugin list` as enabled; all six hook events fire with `cwd`, `hookEventName` and `PLUGIN_ROOT`; an injected `systemMessage` reaches the model; a Stop `continue` re-enters the loop.
[^agy-hooks-doc]: Hook schema, events, tool names and the stdin/stdout contract.
[^agy-plugins-doc]: Plugin layout; skills are invoked with `/<skill-name>`.
