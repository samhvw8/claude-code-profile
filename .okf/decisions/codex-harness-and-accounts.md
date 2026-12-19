---
type: Decision
title: "codex harness integration and file-backed multi-account isolation"
description: "2026-12-09: Built-in codex harness mirrors profiles via CODEX_HOME, never mutates global ~/.codex/config.toml on sync, injects MCP only in isolated renders, isolates accounts via dangling auth.json symlink + cli_auth_credentials_store=file, respects /hooks trust, and selects pools by LRU."
tags: [decision, codex, harness, accounts]
status: stable
decided: 2026-12-09
covers:
  - internal/profile/codex.go
  - internal/profile/codex_accounts.go
  - internal/profile/render_codex.go
  - internal/profile/accounts.go
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: codex-probes
    resource: "Live probes against codex-cli 0.175.0 (2026-12-09)"
    title: OpenAI Codex CLI 0.175.0 live verification
---

# Decision

Register `codex` as a built-in harness (`profile.HarnessCodex`) alongside `claude`, `agy`, `opencode`, `omp`, and `pi`, using `CODEX_HOME` as its single isolation root.

1. **Global sync (`hordo codex sync`) never edits `~/.codex/config.toml`.**
   - `codexSyncTo` writes only `AGENTS.md` (merged `CLAUDE.md`, rules, and output style), `skills/`, `prompts/`, `agents/*.toml`, and `hooks.json` (`0600`), tracking copies in `~/.hordo/state/codex.json`.
   - Codex stores user settings, trust, and MCP servers in `~/.codex/config.toml` (which Codex owns and rewrites). Following hordo's rule against modifying program-owned config files, global sync skips `mcp.json` with a diagnostic note rather than editing `~/.codex/config.toml`.
2. **Isolated sessions (`hordo run`) merge `mcp.json` into `<render>/config.toml`.**
   - `RenderCodexSessionWithAccountAt` creates `~/.hordo/state/render/codex/<key>/`, copies the user's `config.toml` into `<render>/config.toml` (`0600`), injects `[mcp_servers.<name>]` from `<profile>/mcp.json`, and sets `CODEX_HOME=<render>`.
   - Runtime state (`sessions/`, `log/`, `sqlite/`, `memories/`, `history.jsonl`, `models_cache.json`, `version.json`) is allowlist-symlinked from real `CODEX_HOME` so conversation history stays shared.
3. **Accounts isolate via `cli_auth_credentials_store = "file"` and a dangling `auth.json` symlink.**
   - Each `codex` account owns `<account>/codex-home/auth.json` (`0700` dir, `0600` file).
   - For account runs, `<render>/config.toml` sets `cli_auth_credentials_store = "file"` and `<render>/auth.json` is symlinked to `<account>/codex-home/auth.json` before launch (`ensureCodexAccountAuthLink`).
   - Verified live on `codex-cli 0.175.0`: when `render/auth.json` is a dangling symlink into `account/codex-home/auth.json`, `codex login status` reports `Not logged in`, and `codex login --with-api-key` follows the symlink and writes `auth.json` (`0600`) inside the account folder without touching `~/.codex/auth.json` or macOS Keychain.
4. **Never bypass `/hooks` trust prompts.**
   - `hordo` writes adapted `hooks.json` (`0600`) and relies on Codex's native `/hooks` security review rather than passing `--dangerously-bypass-hook-trust`.
5. **Account pools use least-recent-use (`LRU`).**
   - Codex CLI provides no non-interactive quota API. `internal/accountusage` stats `<account>/codex-home/auth.json` (non-empty) for login status, reports `NoCodexUsage`, and ranks `--account auto` / `auto:<pool>` by oldest `.ccp-last-used`.
6. **Symlinked `SKILL.md` skills route through hordo-owned hop symlinks.**
   - Live probe on `codex-cli 0.175.0` confirmed Codex follows directory symlinks (even two hops) but silently skips any skill whose `SKILL.md` entry is itself a symlink (for example, dotfile managers symlinking individual files into `~/.hordo/hub/skills/`).
   - When `os.Lstat` sees a symlinked `SKILL.md` resolving to a real `SKILL.md`, `codexSyncSkills` creates a hop symlink (`~/.hordo/state/codex-skills/<name>` globally, `<render>/.ccp-skill-links/<name>` in renders) pointing to the resolved real directory (`filepath.Dir(resolved)`), links `skills/<name>` to the hop symlink so `SKILL.md` is seen as a regular file, prunes unused hops on sync, and cleans `codex-skills/` on `hordo codex remove`.

# Rejected alternatives

- **Editing global `~/.codex/config.toml` on `ccp codex sync`:** couples `ccp` to a file `codex` rewrites on TUI changes (setting models, approval modes, project trust) and violates ownership separation.
- **Sharing `~/.codex/auth.json` or Keychain across accounts:** prevents concurrent isolated logins and mixes credentials between work/personal pools.
- **Separate `CODEX_HOME` per account without shared `sessions/` symlink:** splits session resume history across accounts when switching pools on the same project.

# Verification (2026-12-09, `codex-cli 0.175.0`)

- `ccp doctor --probe codex`: `OK (flags + contract + render-load + temp render of 'e2e')` (`codex mcp list --json` in isolated temp `CODEX_HOME`).
- `ccp codex sync`: `codex debug prompt-input` saw merged `AGENTS.md` (`CLAUDE.md` + rules + style), linked `skills/`, and `agents/*.toml`.
- `ccp run --account cx1 -- codex mcp list --json`: loaded injected `mcp.json` server cleanly.
- `ccp run --account cx1 --style none -- codex debug prompt-input`: confirmed `--style none` omitted the style section from `AGENTS.md`.

# Unbound codex accounts (2026-12-16)

- `codex` accounts follow the same unbound model as `agy` (`IsProfilelessHarness`): `ccp account add <name> --harness codex` omits `profile` in `.ccp-account.toml`, legacy `profile` fields are normalized to empty on read, and `RelinkCodexAccount` is removed (`--relink` returns a Claude-only error).
- `CodexSessionLaunch` supports profileless launches (`p == nil`) by rendering `_none--acct-<name>` with `lockRenderDir` protection, `account/codex-home/` state, user's global non-auth entries (`AGENTS.md`, `skills`, `rules`, `plugins`, `skills_cache`), `config.toml` (`cli_auth_credentials_store = "file"`), and `atomicSymlink` `auth.json` symlink.
- Plain `--account auto -- codex` selects across all `codex` accounts (`AccountsByHarness`) by LRU.
- `ValidateAccountName` rejects `--acct-` substrings so `CodexRenderDirAccount` and `RemoveCodexAccountRenders` isolate each account's render directories without suffix collisions, and `codexSyncSkills` updates skill links before pruning unused hop symlinks.

# Hook IR translation (`internal/hookadapt`, 2026-12-18)

- Instead of copying raw Claude `hooks.json` entries to Codex unchanged, `internal/hookadapt` defines a canonical two-layer IR (`Spec`/`Capabilities` + `Event`/`Verdict`/`Codec`) shared by `AgyCodec` (`hordo hook-adapt agy`) and `CodexCodec` (`hordo hook-adapt codex`).
- `codexSyncTo` writes both `claude-hooks.json` (ported Claude command hooks, `0600`) and `hooks.json` (Codex-adapted dispatcher commands calling `hordo hook-adapt codex <event> <claude-hooks.json>`, `0600`), referencing the permanent snapshot directory in immutable `RenderCodexSession` builds.
- `CodexCodec` covers all 14 Codex CLI 0.178.0 hook events (`SessionStart`, `SubagentStart`, `UserPromptSubmit`, `PreToolUse`, `PermissionRequest`, `PostToolUse`, `PreCompact`, `PostCompact`, `SubagentStop`, `Stop`, `SessionEnd`, `PreModelRequest`, `PostModelRequest`, `Interrupt`), translates tool matchers (`Edit`/`Write`/`MultiEdit` -> `apply_patch`, `Task`/`Agent` -> `spawn_agent`), extracts `file_path` and `Write`/`Edit` classification from `apply_patch` payloads, flags hosted-tool matchers (`WebSearch`, `WebFetch`), omits `"ask"`/`continue`/`stopReason`/`suppressOutput`/`decision` on `PreToolUse` so Codex never fails the hook, and gives `continue: false` precedence on `Stop`/`SubagentStop`.
