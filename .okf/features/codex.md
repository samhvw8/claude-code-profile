---
type: Feature
title: "codex (OpenAI Codex CLI) integration"
description: "Mirroring a profile into OpenAI Codex CLI's CODEX_HOME (~/.codex): merged AGENTS.md, skills, prompts, TOML agents, hooks.json, isolated session MCP injection, multi-account auth, and doctor probes."
resource: internal/profile/codex.go
covers:
  - internal/profile/codex.go
  - internal/profile/codex_test.go
  - internal/profile/codex_accounts.go
  - internal/profile/render_codex.go
  - internal/profile/render_codex_test.go
  - internal/profile/harness_contract.go
  - cmd/harness.go
tags: [feature, integration, codex]
generated: { by: google-antigravity/gemini-4-neon, at: 2026-12-09T15:00:00Z }
sources:
  - id: codex-cli-probes
    resource: "Live probes of codex-cli 0.175.0 (codex debug prompt-input, codex mcp list --json, codex login --with-api-key, 2026-12-09)"
    title: OpenAI Codex CLI 0.175.0 CODEX_HOME and auth isolation probes
---

# What reaches codex, and how

`codex` reads none of `~/.claude`. Instead it resolves everything relative to `CODEX_HOME` (default `~/.codex`, or `$CODEX_HOME` when set). `ccp codex sync` mirrors a profile globally via [`codexSyncTo`](internal/profile/codex.go), and `ccp run` renders an isolated `CODEX_HOME` when needed via [`RenderCodexSessionWithAccountAt`](internal/profile/render_codex.go):[^codex-cli-probes]

| Profile part | Target under `CODEX_HOME` | Global sync (`ccp codex sync`) | Isolated `ccp run` render |
|--------------|---------------------------|--------------------------------|---------------------------|
| `CLAUDE.md` + `rules/` | `AGENTS.md` | Copied/merged (with active output style appended), owned by `~/.ccp/state/codex.json` | Copied/merged (with `--style` override applied) |
| Output style | `AGENTS.md` (footer section) | Appended to `AGENTS.md`; tracked in carrier ledger (`harness: "codex"`) | Appended unless `--style none` |
| Skills | `skills/<name>` | Symlinked to hub item directory, or via `~/.ccp/state/codex-skills/<name>` hop symlink when `SKILL.md` is itself a symlink | Symlinked from profile skills, or via `<render>/.ccp-skill-links/<name>` when `SKILL.md` is a symlink |
| Commands | `prompts/<name>.md` | Symlinked to hub command markdown (flat files) | Symlinked from profile commands |
| Agents | `agents/<name>.toml` | Converted from Claude agent frontmatter/body via copy ledger | Converted into `<render>/agents/` |
| Hooks | `hooks.json` | Copied (mode `0600`) in native Claude Code `hooks.json` schema (`SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse`, `Stop`, `SubagentStart`, `SubagentStop`, `PreCompact`, `PostCompact`, `PermissionRequest`, `SessionEnd`) | Copied (mode `0600`) |
| `mcp.json` | `config.toml` (`[mcp_servers]`) | **Never modified**; global sync prints a note naming skipped MCP servers | Merged into `<render>/config.toml` (`0600`) on top of user's `config.toml` |

Design rationale: [codex harness and accounts decision](/decisions/codex-harness-and-accounts.md).

# Agents and hooks

- **TOML agents (`agents/*.toml`):** `convertCodexAgent` writes Codex native multi-agent TOML (`name`, `description`, `developer_instructions`, plus optional `model` when mapped).
- **Hooks (`hooks.json`):** Codex shares Claude Code's `hooks.json` event and payload schema directly, so no hook adapter is needed. First-run hook trust still requires the user's `/hooks` review inside Codex (`ccp` never injects `--dangerously-bypass-hook-trust`).

# Session isolation, shims, and account rules

- **Per-session isolation (`ccp run`):** Reuses global `CODEX_HOME` only when it already mirrors the target profile with matching `mcp.json` and no `--style` override and no `--account`; otherwise renders `~/.ccp/state/render/codex/<key>/` with allowlisted symlinks to user `sessions/`, `log/`, `sqlite/`, `memories/`, `models_cache.json`, `history.jsonl`, `version.json`, and `auth.json` (when not bound to a ccp account), and launches with `CODEX_HOME=<render>`.
- **Project shims (`ccp use --harness codex`):** Sets `CCP_CODEX_PROFILE` in `mise.local.toml` (`.envrc` fallback) and ensures `~/.ccp/bin/harnesses/codex` is written.
- **Global account shim (`ccp account use [-g|--profile <p>] --harness codex`):** Saves `[account_rules]` in `ccp.toml` (with `-g`) or `account_codex` in `profile.toml` and installs `~/.ccp/bin/codex`, so plain `codex` applies the global or per-profile account rule.

# Multi-account support (`--harness codex`)

`ccp account add <name> --harness codex` creates an unbound `~/.ccp/accounts/<name>/` (`harness = "codex"`, no profile binding) and a `codex-home/` directory (`0700`):

- On `ccp run --account <name>`, `ccp` always renders an isolated `CODEX_HOME`, copies/writes `config.toml` (`0600`) with `cli_auth_credentials_store = "file"`, and symlinks `<render>/auth.json -> <account>/codex-home/auth.json` (even before login, when dangling).
- Signing in with `codex login` or `codex login --with-api-key` writes credentials through that symlink straight into `<account>/codex-home/auth.json` (`0600`).
- **Quota & pools:** Codex CLI exposes no quota/rate-limit API, so `internal/accountusage` reports `NoCodexUsage` and `--account auto` / `auto:<pool>` picks the signed-in account used least recently (`.ccp-last-used`).

# Verification (`ccp doctor --probe codex`)

- [`VerifyCodexHelpContract`](internal/profile/harness_contract.go) asserts `codex mcp`, `codex login`, and `codex features` subcommands exist on `PATH`.
- [`ProbeCodexNoLeak`](cmd/doctor.go) temp-renders a synthetic marker profile (`AGENTS.md`, `hooks.json`, `mcp.json`, `agents/*.toml`), sets `CODEX_HOME=<tempRender>`, runs `codex mcp list --json`, and confirms rendered servers load without global config leakage.

[^codex-cli-probes]: Confirmed on `codex-cli 0.175.0`: `codex debug prompt-input`, `codex mcp list --json`, and `codex login --with-api-key` over a dangling `auth.json` symlink.
