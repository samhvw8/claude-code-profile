---
name: ccp
description: "Use and manage ccp (Claude Code Profile Manager CLI). Use when switching or creating profiles, configuring per-project profiles or per-harness shims (`ccp use --harness`), running isolated harness sessions (`ccp run`, `--style`), switching output styles (`ccp profile style`), running `ccp doctor --probe`, linking hub items or project-only skills (`ccp project install --link`), managing Claude, agy, or codex accounts/pools/tokens (`ccp account`, `--account auto`), finding or resuming conversations/sessions across profiles, accounts, or harnesses, or initializing/migrating ccp. For Go development of ccp itself, use `ccp-dev`."
---

# ccp — Claude Code Profile Manager

Manage Claude Code and multi-harness configurations (`claude`, `agy`, `codex`, `opencode`, `omp`, `pi`) from one central hub (`~/.ccp/hub/`).

## Installation & Init

```bash
# Install via mise (preferred) or Go
mise use -g github:samhvw8/claude-code-profile
# or: go install github.com/samhvw8/claude-code-profile/cmd/ccp@latest

ccp init                                   # Migrate ~/.claude into ~/.ccp/hub + profiles/default
```

## Core Concepts

| Concept | Purpose |
|---|---|
| **Hub** | Reusable skills, agents, hooks, rules, commands, output-styles, settings-templates, bundles (`~/.ccp/hub/`) |
| **Profile** | Named config referencing hub items via symlinks (`~/.ccp/profiles/<name>/`) |
| **Source** | External git/HTTP repo providing installable skills/items (`~/.ccp/sources/`) |
| **Settings Template** | Complete `settings.json` base in the hub (`settings-templates/`) |
| **Activation** | Global symlink, project env (`mise.toml`/`.envrc`), project harness shim, or per-session `ccp run` |

## Common Workflows

### Switch Profiles & Per-Harness Project Shims

```bash
ccp use dev -g                             # Global: ~/.claude -> ~/.ccp/profiles/dev
ccp use dev                                # Project: updates mise.toml or .envrc
ccp use dev --local                        # Project: writes CLAUDE_CONFIG_DIR to mise.local.toml
ccp use dev --harness agy [--local]        # Set CCP_AGY_PROFILE in mise.local.toml + ~/.ccp/bin/harnesses/agy shim
ccp use --harness agy --clear [--local]    # Remove project agy override (CCP_BYPASS=1 skips any shim)
ccp use --show                             # Show global profile and active CCP_*_PROFILE overrides
ccp which [--path]                         # Show active profile (and account) or directory path
```

`ccp use <profile> --harness <h>` supports `claude`, `agy`, `opencode`, `omp`, and `pi` via shared pass-through shims in `~/.ccp/bin/harnesses/`. Plain harness commands inside that project automatically launch in isolated session renders for that profile.

### Per-Session Isolated Harness Runs (`ccp run`)

Use `ccp run` when a session should run on a non-active profile, apply a one-off `--style`, or avoid mutating global harness directories:

```bash
ccp run dev -- agy                         # Isolated render under ~/.ccp/state/render/agy/dev
ccp run dev -- opencode --standalone       # Isolated opencode session (--standalone added automatically for prompts)
ccp run dev -- omp                         # Isolated omp session via overlay.yml + --append-system-prompt
ccp run dev -- pi                          # Isolated pi session via --agent-dir
ccp run dev --style concise -- agy         # Single-session output style override without editing profile
ccp run dev -- --model <id>                # Leading '-' after '--' passes flags to default harness/claude
```

When no `--style` override is passed, the global harness config is already opted in and synced to that profile (zero drift, no ~/.claude leak on `omp`), `ccp run` takes a zero-render fast path; otherwise it prepares a fingerprinted per-session render directory.

### Link Hub Items & Settings Sync

Profile name comes first, then `<type>/<name>`. Agents and rules keep `.md` (`agents/reviewer.md`, `rules/guide.md`):

```bash
ccp link default skills/coding             # Link hub item into profile
ccp unlink default skills/coding           # Unlink item (hook links update settings.json immediately)
ccp link [profile]                         # Interactive picker
ccp hub add skills my-skill --from-profile=default   # Promote profile-local item into hub and link back
```

`settings.json` combines the template, `settings-fragment.json`, and linked hooks. Manual edits survive only once captured:

```bash
ccp profile capture default                # Save manual non-hook settings edits to settings-fragment.json
ccp profile sync default [--force]         # Relink items + regenerate settings.json (--force drops uncaptured keys)
ccp profile sync --harness agy,omp         # Sync active profile + opt in named built-in harnesses
```

- Always name the profile (`ccp profile sync dev`) when `CLAUDE_CONFIG_DIR` is set.
- A non-active profile syncs Claude Code only; active-profile syncs refresh every previously opted-in harness automatically.
- `profile.ValidateProfileName` blocks `"shared"`, `.`/`..`, leading dots, slashes, colons, semicolons, and whitespace.

### Output Styles Across Harnesses

Link one or more `output-styles/<name>.md` files into a profile, then inspect or switch:

```bash
ccp link default output-styles/ste-lite.md
ccp profile style [--profile dev]          # List linked styles and show active style
ccp profile style ste-lite [--profile dev] # Set default style across Claude Code, agy, omp, opencode, pi
ccp profile style none [--profile dev]     # Clear outputStyle override
ccp run dev --style ste-lite -- agy        # Override style for one session only
```

`ccp agy sync` also generates a `/output-style` skill inside `plugins/ccp/` so you can inspect or switch styles inside an `agy` session.

### Find & Install Sources

```bash
ccp find <query>                           # Search skills.sh
ccp find -r github <query>                 # Search GitHub
ccp install owner/repo                     # Add source + interactive install
ccp install owner/repo skills/x --link .   # Install and link to active profile
ccp install owner/repo skills/x --clone    # Editable local copy instead of shadow symlink
ccp source list | update                   # List or update installed sources
```

### Diagnostics & Live Probes (`ccp doctor`)

```bash
ccp doctor                                 # Check hub links, manifests, orphan logins, MCP drift, and shims
ccp doctor --fix                           # Prune broken hub links and repair stale ~/.ccp/bin/harnesses shims
ccp doctor --probe                         # Verify CLI flag/subcommand contracts + live omp RPC no-leak + temp renders
ccp doctor --probe omp                     # Probe a single harness (agy, opencode, omp, pi)
```

### Global Harness Sync Commands (`ccp agy`, `omp`, `opencode`, `pi`)

All four are hidden commands for opting into or checking global harness config folders (not needed when relying solely on `ccp run` / per-harness shims):

- **omp:** `ccp omp link|unlink|list|sync` (`--profile <name>`) — mirrors `AGENTS.md`, skills, agents, commands, `RULES.md`, and `APPEND_SYSTEM.md`; inert Claude hooks are skipped cleanly.
- **opencode:** `ccp opencode sync` — writes converted agents, commands, and `output-style.md` into `~/.config/opencode/` (only touches files ccp wrote).
- **agy:** `ccp agy sync` — writes `AGENTS.md`, `GEMINI.md`, converted rules/agents, linked skills, and `plugins/ccp/` (`hooks.json` via `ccp hook-adapt`, commands as skills, non-conflicting `mcp_config.json` servers).
- **pi:** `ccp pi sync` — applies configured built-in harness links and `APPEND_SYSTEM.md` output style into `~/.pi/agent/`.

## Accounts & Pools

An **account** (`~/.ccp/accounts/<name>/`) holds one isolated Claude or `agy` login linked to a profile. A **pool** (`ccp account pool <name> <pool>`) shares seats across profiles for `--account auto:<pool>`.

```bash
ccp account                                # List accounts (HARNESS, PROFILE, POOL, TOKEN, usage) + unmanaged logins
ccp account --json                         # Managed accounts JSON
ccp account add ca1 companyA [--pool corp] # Create Claude account (log in once via 'ccp run --account ca1' -> /login)
ccp account add agy1 companyA --harness agy # Create agy account (isolated file token under ~/.gemini/antigravity-cli-ccp-agy1)
ccp account pool ca1 corp                  # Assign account to pool (--clear removes)
ccp account remove ca1 [--all] [--force]   # Log out account (--all also removes folder + agy data dir; rm alias)
```

- **Shared `setup-token` (`ccp account token`):** run `claude setup-token` while signed in to the same claude.ai seat, store via `pbpaste | ccp account token ca1` (`--clear` removes), and `ccp run other --account ca1` runs on unlinked profiles without waiting for active sessions to close. Note: token runs lack claude.ai web connectors; `ccp` warns within 14 days of the 365-day expiry.
- **Default profile login rule (`ccp account use`):** bind an account or auto rule to a profile so plain `claude` (via `~/.ccp/bin/claude` shim on `PATH`) selects it automatically:
  ```bash
  ccp account use auto --profile companyA
  ccp account use auto:corp --profile acme
  ccp account use [--clear] [--profile companyA]
  ```
- **One-off account launches:**
  ```bash
  ccp run companyA --account auto [-- claude -c]   # Freest Claude account (or '-- agy' for agy)
  ccp run acme --account ca1 --relink              # Move linked profile when no Claude session runs on ca1
  eval "$(ccp env --account ca1)"                  # Current shell only (Claude-only)
  ccp session --account ca1                        # Subshell on ca1 (Claude-only)
  ```
- **Auto pick order:** Claude accounts read 5h/7d usage cached 5 minutes (`agy` rotates by `.ccp-last-used`), preferring seats under 80% (5h) and 95% (7d), lowest usage first, then least recently used.
- **Migrate existing logins:** run `ccp migrate --accounts [--dry-run]` from a plain terminal (no Claude Code running on those logins) to convert profile logins into named accounts, then bind `ccp account use default --profile default`.

## Finding & Resuming Sessions Across Harnesses

### 1. Check Active Context First

Run these in the target directory to identify the active profile and any per-harness account rule (`account`, `account_agy`, `account_codex`):

```bash
ccp which                                  # Active profile & account (or ccp which --all in newer builds)
ccp use --show                             # Global profile and active CCP_*_PROFILE overrides
ccp account                                # Managed accounts and profile account rules
```

### 2. Per-Harness Session Storage & Isolation

| Harness | Where sessions live | Shared or isolated | How to list / resume |
|---|---|---|---|
| `claude` | `~/.ccp/profiles/shared/projects/<encoded-cwd>/*.jsonl` (or `~/.ccp/profiles/<profile>/projects/` when `projects` is `isolated` in `ccp.toml`; token runs symlink `projects` from the profile) | Shared across profiles & Claude accounts by default | `claude -c` / `claude --resume [id]`, or `ccp run <profile> -- claude --resume` when isolated |
| `agy` | Default login: `~/.gemini/antigravity-cli/`; managed accounts: `~/.gemini/antigravity-cli-ccp-<account>/` (`conversations/`, `brain/<id>/.system_generated/logs/transcript.jsonl`, `conversation_summaries.db`, `history.jsonl`) | **Isolated per account** (`--app_data_dir` isolates both auth token and conversations; profiles without `account_agy` share default login) | Default login: `CCP_BYPASS=1 agy conversations list`, `CCP_BYPASS=1 agy -c`, `CCP_BYPASS=1 agy -r <id>`; managed account: `ccp run --account <name> -- agy conversations list`, `ccp run --account <name> -- agy -r <id>` |
| `codex` | Default login (and renders without `--account`): `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl` (`history.jsonl`, `state_5.sqlite`); managed accounts: `~/.ccp/accounts/<account>/codex-home/sessions/YYYY/MM/DD/rollout-*.jsonl` | Shared across profiles on default login; **isolated per managed account** | `codex resume`, `codex resume --last`, `codex resume --all` (all CWDs); use `CCP_BYPASS=1 codex resume --all` for default login or `ccp run --account <name> -- codex resume --all` for a managed account |
| `omp` | `~/.omp/agent/sessions/<encoded-cwd>/*.jsonl` | **Shared across `ccp` profiles** (isolated only with `OMP_PROFILE`/`--profile` or `--session-dir`) | `omp -c` / `omp -r [id-or-path]`; import sessions via `omp --from-claude`, `omp --from-codex`, `omp --from-agy` |
| `opencode` | `~/.local/share/opencode/opencode.db` (SQLite) | **Shared across `ccp` profiles** (`OPENCODE_CONFIG_DIR` isolates config only) | `opencode session list`, `opencode -c`, `opencode -s <session-id>`, `opencode session export <id>` |
| `pi` | `~/.pi/agent/sessions/<encoded-cwd>/*.jsonl` | **Shared across `ccp` profiles** (`ccp` passes `--session-dir ~/.pi/agent/sessions` / `PI_CODING_AGENT_SESSION_DIR`) | `pi -c`, `pi -r`, `pi --session <path|id>`, `pi --fork <path|id>` |

### 3. Cross-Account & Cross-Session Search Recipes (Read-Only)

- **`agy` workspace/title lookup across every account folder:**
  ```bash
  for db in ~/.gemini/antigravity-cli*/conversation_summaries.db; do
    echo "=== $db ==="
    q="SELECT conversation_id, last_modified_time, title, workspace_uris FROM conversation_summaries WHERE workspace_uris LIKE '%<folder>%' ORDER BY last_modified_time DESC LIMIT 10;"
    sqlite3 -readonly "$db" "$q" 2>/dev/null || sqlite3 -readonly "file:$db?immutable=1" "$q"
  done
  ```
- **`agy` full-text grep across compact transcripts:**
  ```bash
  rg --hidden -l "<term>" ~/.gemini/antigravity-cli*/brain/*/.system_generated/logs/transcript.jsonl
  ```
  - Paths under `antigravity-cli/` belong to the default login (`CCP_BYPASS=1 agy -r <id>`).
  - Paths under `antigravity-cli-ccp-<name>/` belong to managed account `<name>` (`ccp run --account <name> -- agy -r <id>`).
  - On macOS, reading `~/.gemini/antigravity-cli/` from inside a sandboxed `agy` session may require bypassing the sandbox.
- **`claude`:**
  ```bash
  rg -l "<term>" ~/.ccp/profiles/shared/projects ~/.ccp/profiles/*/projects
  ```
- **`codex`:**
  ```bash
  rg -l "<term>" ~/.codex/sessions ~/.ccp/accounts/*/codex-home/sessions
  ```
- **`omp` and `pi`:**
  ```bash
  rg -l "<term>" ~/.omp/agent/sessions
  rg -l "<term>" ~/.pi/agent/sessions
  ```
- **`opencode`:**
  ```bash
  opencode session list
  sqlite3 -readonly ~/.local/share/opencode/opencode.db "SELECT id, title, directory, time_updated FROM session ORDER BY time_updated DESC LIMIT 10;"
  ```

> **Never** symlink or merge `conversation_summaries.db` or `conversations/` between two `agy` accounts: concurrent sessions corrupt the SQLite/protobuf state, and conversation auth is tied to the signed-in Google account.

## Project-Only Skills (Linked)

Link skills from a private or team repo into one project without polluting `~/.ccp/ccp.toml`:

```bash
ccp project install https://github.com/<org>/<repo> skills/a --link
ccp project list
ccp project update
ccp project install                        # Recreate links from project ccp.toml/ccp.lock
ccp project remove skills/a                # Remove link; leaves source clone intact
```

`ccp.toml`, `ccp.lock`, and links are added to `.git/info/exclude`; existing unmanaged `ccp.toml` files without ccp's header are left untouched.

## Picker Controls (`fzf`-style)

- **Normal mode:** `↑`/`↓` navigate, `Tab`/`Space` toggle, `a` select all/none, `f` filter checked, `/` enter search, `Enter` confirm.
- **Search mode (after `/`):** type to fuzzy-filter, `↑`/`↓` navigate, `Tab` toggle, `Enter` confirm, `Esc` clear search.

## Troubleshooting

| Symptom | Cause & Fix |
|---|---|
| Same email on every account | Browser auto-approved `/login` with one claude.ai session; sign out or use Incognito, then `/logout` and `/login` again |
| Logged in, shows `(not logged in)` | Check `claude auth status` (`configDirectory` must be the account folder); use `ccp account use` shim instead of hand wrappers |
| Shared MCP missing on another account | Put shared servers in `<profile>/mcp.json` (`ccp doctor --fix` collects account-only MCP drift) |
| Legacy `ccp use <p> --accounts` | Deprecated in favor of `ccp account use auto[:<pool>]` |
| `ccp` shim blocks real binary | Set `CCP_BYPASS=1` for one invocation to run the underlying binary untouched |
| Conversations missing after switching `agy`/`codex` account | `agy` (`--app_data_dir`) and `codex` (`codex-home`) isolate conversations per account; nothing is deleted. Use `CCP_BYPASS=1 agy -c` / `CCP_BYPASS=1 codex resume --all` for default login, or `ccp run --account <name> -- agy conversations list` / `codex resume --all` for a managed account |
