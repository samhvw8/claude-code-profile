---
type: Decision
title: "Harness profile management: per-session renders, output style switching, and roadmap"
description: "2026-12-07: Core Option A accepted and implemented — per-session render folders under ~/.hordo/state/render/<harness>/<key>/, isolated launch recipes via hordo run (agy, codex, opencode, omp, pi), pi 1.8.0 --agent-dir isolation, output style switching (hordo profile style, hordo run --style, agy /output-style skill), hordo doctor --probe, strict TOS-safe zero-binary-modification boundary, and remaining roadmap phases."
tags: [decision, harness, cli, ux]
status: stable
decided: 2026-12-07
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: proposal
    resource: ~/.cache/agent-ops/261128-ccp-ux-redesign-proposal.md
    title: First proposal (grammar, render folders, why) reviewed below
  - id: review-fable
    resource: ~/.cache/agent-ops/261128-ccp-ux-review-fable.md
    title: Independent review by Claude Fable
  - id: review-neon
    resource: ~/.cache/agent-ops/261128-ccp-ux-review-neon.md
    title: Independent review by Gemini 4 Neon (agy)
  - id: review-neon-2
    resource: ~/.cache/agent-ops/261128-ccp-harness-draft-review-neon.md
    title: Second review by Gemini 4 Neon (draft decision and the agy account issue)
  - id: probe
    resource: live runs on 2026-11-28 (agy 1.5.19, opencode 2.4.2, omp 19.2.1, pi 1.7.0)
    title: Layering and trust probes, recorded below
---

# Status

**Core per-session isolation and output style switching (Option A) are accepted and implemented as of 2026-12-07.**
Command-surface cleanup, `ccp why`, `ccp ls`, global `--json` contract, and adding Harness as the 7th concept
([account concept](/decisions/account-concept.md)) remain deferred on the roadmap below.

## Implemented (2026-12-07)

- **Per-session render folders** under `~/.hordo/state/render/<harness>/<key>/` (`<profile>` or
  `<profile>--style-<slug>`), with render-local copy state (`.ccp-state.json`) so session renders never
  mutate global harness opt-in state (`agy.json`, `opencode.json`, `harnesses/pi.json`, or `output-style-carriers.json`).
  Cleaned automatically by `hordo reset`.
- **`hordo run` launch isolation** for `agy`, `codex`, `opencode`, `omp`, and `pi`: reuses the global harness config
  when it already mirrors the target profile and no `--style` override is set; otherwise renders the
  session folder with allowlisted user config symlinks and launches with each harness's isolation flags/env.
- **`pi 1.8.0` `--agent-dir` finding:** Probing `pi 1.8.0` (`pi --agent-dir <R> --session-dir ~/.pi/agent/sessions --mode rpc --no-session`)
  confirmed that `--agent-dir` and `--session-dir` (space-separated, as `pi 1.8.0` rejects `=` syntax;
  subcommands like `list` use `PI_CODING_AGENT_DIR`) isolate `AGENTS.md`, `APPEND_SYSTEM.md`, `skills/`,
  and `prompts/` with zero global leaks when auth/models/settings/extensions are symlinked by allowlist,
  eliminating the `ccp-profile.ts` extension workaround from the 2026-11-28 draft.
- **`omp 19.4.8` `APPEND_SYSTEM.md` finding:** `disabledProviders: [native]` in `overlay.yml` blocks
  global `AGENTS.md`, `rules/`, `skills/`, and `agents/`, but `omp` still loads `~/.omp/agent/APPEND_SYSTEM.md`
  unless `--append-system-prompt` overrides it. Isolated `omp` runs render `<render>/APPEND_SYSTEM.md`
  (empty when no style) and pass `--append-system-prompt=<render>/APPEND_SYSTEM.md`, while unsetting
  `CLAUDE_CONFIG_DIR`.
- **Output style switching:** `hordo profile style [style|none] [--profile <p>]` updates `settings-fragment.json`,
  applies `settings.json`, and syncs opted-in global harnesses; `hordo run --style <name|none>` overrides style
  per session across `claude`, `agy`, `codex`, `opencode`, `omp`, and `pi`; `agy` also receives `plugins/hordo/skills/output-style/SKILL.md`
  (`/output-style`) when the profile links output styles.
- **`hordo doctor --probe [harness]`:** Non-model check verifying required launch flags on `PATH` and temp-rendering the active profile (plus `agy plugin validate --json` for `agy` and `codex mcp list --json` no-leak check for `codex`).

## Addendum (2026-12-09): Built-in `codex` harness & per-harness `hordo account use`

- **Built-in `codex` support:** Added `codex` to `hordo run`, `hordo use --harness codex` (`HORDO_CODEX_PROFILE`), `hordo codex sync|status|remove`, `hordo profile sync --harness codex`, `hordo account --harness codex`, and `hordo doctor --probe codex` ([codex decision](/decisions/codex-harness-and-accounts.md)).
- **Per-harness global account shims:** `hordo account use [<name>|auto|auto:<pool>] --profile <p> --harness <claude|agy|codex>` stores `account`, `account_agy`, or `account_codex` in `profile.toml`, creates `~/.hordo/bin/{claude,agy,codex}`, and auto-applies the rule during `hordo run` when `--account` is omitted.

## TOS-safe boundary

`hordo` **never modifies, patches, or tampers with any harness binary** (`agy`, `claude`, `codex`, `opencode`, `omp`, `pi`).
All multi-profile isolation and context parity use only public or documented CLI flags, environment variables,
configuration files, and official plugin/extension formats.

## Remaining roadmap

1. **Read-only introspection & agent contract:** `ccp why <item> [--in <harness>]`, `ccp ls` matrix, `--json` schema, and `--dry-run`.
2. **Command-surface cleanup:** Unify per-harness commands under `ccp harness <id> ...`, deprecate duplicate aliases, and revisit Harness as a 7th concept.
3. **Deeper context parity (within native harness contracts):** Evaluate `opencode` TypeScript hook adapter / additional custom harness presets where harnesses expose official extension points.

# Goal

ccp manages profiles (context, skills, rules, hooks, agents, commands, styles, settings, accounts)
for every harness: Claude Code, agy, omp, opencode, pi and custom plugins. Today each global-folder
harness holds one profile for every session, follows only the profile `~/.claude` points to
(`harnessProfile`, `cmd/follow.go`), and ccp writes into folders the harnesses own.

# Probe results (2026-11-28)

Marker context, rule, skill and agent files in a probe folder per harness; the global folders held
the `default` profile (its context names the agent "Sinzi"). Asked each session which markers it saw
and whether it was told it is Sinzi.[^probe]

| Harness | Channel tested | Probe content loaded | Global content too | Two sessions at once | Trust prompt |
|---|---|---|---|---|---|
| agy 1.5.19 | `--add-dir <dir>`, `-p` and interactive | context, `.agents/rules` (always_on), `.agents/skills` | **yes** (adds) | **isolated**: each saw only its own markers | **none** (interactive, folder under `~/.ccp/state`) |
| opencode 2.4.2 | `OPENCODE_CONFIG_DIR` with the shared service | **nothing**: the running service ignores the client's env | yes | no | n/a |
| opencode 2.4.2 | `OPENCODE_CONFIG_DIR` with `--standalone` | agent | **no** (replaces `~/.config/opencode`) | yes (private server) | n/a |
| omp 19.2.1 | `--add-dir <dir>`, `-p` | `AGENTS.md` only, no rules, skills or agents in that layout | yes (adds) | not tested | n/a |
| pi 1.7.0 | `--skill`, `--append-system-prompt` | skill, context | yes, unless `--no-context-files` (and `--no-skills`) | not tested | n/a |

Consequences:

- **agy works per session but adds to `~/.gemini/config`.** A render folder gives true per-session
  content only when the global folder holds nothing ccp mirrored. Keeping the global copy as a
  fallback means every session loads two profiles.
- **opencode needs `--standalone`.** A client that starts the shared service passes its own env to it:
  the probe started the user's service with a probe folder, and every later client used that config
  until `opencode service restart`. A shim must never start the shared service with a render folder.
- **omp needs a different render layout** (its own rules and skills folders, or `--config` overlays);
  `--skills` is only a glob filter.
- **pi isolates cleanly** with `--no-context-files --no-skills` plus `--skill` and
  `--append-system-prompt`.

# Per-session recipes (verified 2026-11-28)

Four probe runs (one subagent per harness, then re-run by the lead), each with marker files in two
render folders and a project folder; "Sinzi" in the global context and a global skill as leak markers.
All four keep the login in place and keep two sessions with different render folders apart.

| Harness | Launch | Render layout | Global leak | Project files | Gaps |
|---|---|---|---|---|---|
| Claude Code | `CLAUDE_CONFIG_DIR=<profile or account folder>` | the profile folder | none | native | none |
| agy 1.5.19 | `agy --gemini_dir=<R> --app_data_dir=<path from R back to ~/.gemini/antigravity-cli>` | `<R>/config/`: AGENTS.md, GEMINI.md, rules/, skills/, agents/ (+ mcp_config.json, hooks.json when needed) | none | native | both flags hidden (#1784 asks for public ones; `agy acp` has them); agy writes its own files into `<R>/config` (keep them on re-render); account variant (`SSH_CLIENT` + `antigravity-cli-ccp-<name>`) not run |
| opencode 2.4.2 | `OPENCODE_CONFIG_DIR=<R> OPENCODE_DISABLE_CLAUDE_CODE=1 opencode --standalone` | AGENTS.md, rules/, skills/, agent/, command/, opencode.json (the user's, with `instructions: ["<R>/rules/*.md", "CLAUDE.md"]` and `skills.paths: [".claude/skills"]`; both relative entries resolve in the project) | none | native (AGENTS.md, .opencode/, .agents/) plus the project's CLAUDE.md and .claude/skills through the two relative entries (verified) | never without `--standalone` (the shared service takes the env of the client that starts it); commands not checked at runtime |
| omp 19.2.1 | `env -u CLAUDE_CONFIG_DIR omp --config <R>/overlay.yml --append-system-prompt <R>/AGENTS.md`; overlay: `disabledProviders: [native]`, `extensions: [<R>]`, `task.disabledAgents: [global agents not in the profile]` | skills/, rules/ (`alwaysApply: true`), agents/, commands/, mcp.json | global agents need the denylist (omp always loads `~/.omp/agent/agents`) | AGENTS.md, .agents/, .claude/ load; the project's .omp/ does not | overlay lists replace the user's (merge them); MCP from `~/.omp/agent/mcp.json` must be rendered |
| pi 1.7.0 | `PI_HUB_RULES_DIR=<R>/rules pi -e <R>/ccp-profile.ts --skill <R>/skills --prompt-template <R>/prompts --append-system-prompt <R>/AGENTS.md` | AGENTS.md, rules/, skills/, prompts/, and `ccp-profile.ts` (a ccp-owned extension that drops the global AGENTS.md and user-scope skills) | none | native discovery | depends on pi's documented extension API shape; `PI_HUB_RULES_DIR` belongs to the user's own `hub-rules.ts`; `--append-system-prompt` turns off APPEND_SYSTEM.md discovery |

Smallest upstream changes that would remove each workaround: agy public `--gemini-dir`/`--app-data-dir`
on the main command; opencode a global-only Claude toggle (or `CLAUDE_CONFIG_DIR` support); omp skip
`~/.omp/agent/agents` when `native` is disabled; pi a flag to skip only user-level context and skills.

# Improvements tested after the first recipes (2026-11-28)

- **A view, not a bare render.** agy and opencode read their whole config folder from the render
  folder, so the user's own harness state stopped loading: agy listed no MCP servers, opencode
  loaded no plugins. Fix: the session folder holds the profile's entries (ccp-owned) plus a symlink
  to every other entry of the harness's global folder. Tested: agy then listed the user's MCP
  servers, loaded the profile and the project, did not load the global profile, and left every
  symlink in place after the run; opencode loaded `plugins/herdr-agent-state.js` through the view.
  Superseded below: the links come from an explicit allowlist.
- **omp with env vars only.** `PI_CONFIG_FILES=<R>/overlay.yml` replaces `--config`; the context
  goes in as a rule with `alwaysApply: true` (no `--append-system-prompt`); `extensions: [<R>, .omp]`
  loads the project's `.omp/` again; a symlink `<R>/mcp.json` to the user's `mcp.json` brings the MCP
  servers back. Tested in one run: profile, project `.omp` skill, MCP servers, no global profile.
  `CLAUDE_CONFIG_DIR` must still be unset for omp.
- **agy accounts.** The account variant of the agy recipe needs
  `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1`; `SSH_CLIENT` alone runs on the Keychain login
  ([the force variable](/decisions/agy-accounts-file-token-mode.md#the-force-variable-2026-11-28)). Fixed in ccp on
  2026-11-28, and the full launch (per-session folder, relative `--app_data_dir`, `--settings`, the
  force variable) ran on the account's own login with only the session folder's profile loaded.

After the second review (Neon, 2026-11-28), verified in code:

- **The view uses an explicit allowlist, not every entry.** A blanket link would also link SQLite
  files, locks, caches and session folders (omp's `agent.db*`, `*.lock`, `sessions/`), and state that
  should stay per session (agy's `projects/`, `.migrated`). Each harness gets a short list of
  read-only user config to pass through: agy `mcp_config.json`, `hooks.json`, `hooks/`, `plugins/`;
  opencode `plugins/`, `tui.jsonc`, `package.json`; omp `mcp.json`. `opencode.json` is a merged copy
  ccp writes, like the agy session settings.
- **Correction:** ccp's ledger (`copyState.Files`) records the files ccp wrote *inside* `rules/`,
  `agents/` and `skills/`, not top-level entries. A file the user put in one of those global
  folders by hand is not in the profile, so a session folder does not carry it (open question).
- **pi:** `ccp-profile.ts` returns silently when pi's `systemPromptOptions` is missing. It must
  print a warning instead, so an API change in pi cannot turn the filter off unnoticed.
- **Not verified:** agy 1.5.16 added skills from `~/.agents/skills`. `--gemini_dir` may not block
  that folder; it does not exist on this machine.

Proposals, with the second review's verdict:

| Proposal | Verdict | Note |
|---|---|---|
| Plain launch when the session's profile is the one in the global folder | keep | the recipes run only for sessions that need another profile |
| One renderer, two destinations; no hashed folders | keep | agy writes its own state into the folder, and it must survive a re-render |
| Recipes as data in manifests | **deferred** | the four recipes need a YAML overlay, a JSON merge and a TypeScript file; a TOML form for them would become the ad-hoc language the [harness plugin decision](/decisions/harness-plugins-toml-and-exec.md) rejected. Built-in recipes stay Go code |
| `ccp doctor --probe <harness>` | keep, changed | checks that need no model by default (flags exist, `opencode --standalone debug config`, `omp read skill://`, the pi extension loads); `--live` runs the marker test with a model |
| The project's profile drives every harness | keep | `CLAUDE_CONFIG_DIR` from `mise.toml`/`.envrc`; unset it for omp at launch |

# Proposed decision

1. **Render, then point.** ccp renders each harness's view of a profile into
   `~/.ccp/state/render/<harness>/<profile>/` with the same code that fills the global folder today
   (one renderer, two roots; updated in place, no hashes), adds the allowlisted links to the user's
   own harness config, and launches the harness with that row's recipe. When the session's profile
   is the one already in the global folder, the harness starts plain. Launch sets `CCP_PROFILE` and
   `CCP_RENDER` so `ccp why` and `doctor` can tell a session that bypassed ccp.
2. **Plain starts keep working.** Each recipe blocks the global folder, so a per-session launch
   never loads two profiles. ccp keeps mirroring the global (followed) profile into each harness's
   global folder for plain starts, as today.
3. **Launch through `ccp run` first.** Shims only for env-var harnesses that are safe (`claude`
   exists; opencode only with `--standalone`). agy, omp and pi stay on `ccp run` so a flag change
   upstream never breaks the plain binary.
4. **Commands: repair, not replace.** Keep the noun groups (profile, hub, source, account, project,
   harness). Remove the duplicates (`hub link`, `source install`/`source find` duplicates,
   `which`, `plugin`). Give every harness one `ccp harness <id> …` group. Old names stay as hidden
   aliases for at least two releases and print the new form on stderr.
5. **Grammar only where it reads.** `profile@harness+account` is accepted by `run`, `why` and `ls`
   only. `use` stays profile-only and project-scoped (`-g` global), as today. The account pin stays
   `ccp account use`, gaining `--harness agy` and an `[account]` table in `profile.toml` (the old
   string means `claude`). Flags, not sigils, elsewhere: `--to`, `--project`, `--ref`; no `#ref`
   and no unquoted globs in documented forms.
6. **Agent contract.** `--json` on every command with a `schema` version; exit 0 yes or done,
   1 no (for checks such as `why`), 2 error; never prompt without a TTY; `--dry-run` on every
   command that writes.
7. **New read-only commands:** `ccp why <item> [--in <harness>]` and the `ccp ls` matrix
   (harness, profile, mode, health, where).

Rejected from the first proposal (reviews: Fable and Neon): `ccp use work+gt2` (mixes profile and account,
[account rule](/decisions/profile-account-rule.md)); making `ccp use P` global; one grammar replacing
most commands (`add` would carry four jobs); `#ref` and unquoted globs (zsh `extendedglob`
and `nomatch` errors); the global copy as a fallback; `.ccp.yaml` for project discovery (only the
hidden `ccp auto` reads it; projects use `mise.toml`/`.envrc`).

# Open questions for the user

- Accept Harness as the 7th concept, and Settings Template as a hub item type to keep one slot free?
- Files the user put by hand into a harness's global `rules/`, `skills/` or `agents/`: carry them
  into session folders (one link per file), or leave them to plain starts only?
- Order (second review): the agy account fix and its `doctor` note are done; then `why`, `ls` and
  `--json`; then render + `ccp run` (agy with accounts, opencode, omp, pi); then the command cleanup.

Before code: supersede [rules travel in RULES.md](/decisions/omp-rules-travel-in-rules-md.md) for
omp session folders (they carry rules as files with `alwaysApply: true`).

# Runs

Render folders under `~/.ccp/state/render/<harness>/<profile>/` (ccp-owned, updated in place, with
allowlisted links to the user's harness config); one small pi extension ccp owns; the existing
claude shim and an optional opencode shim; a `--json` contract every command keeps;
`ccp doctor --probe`. The global mirror and the follow step stay, with the same render code.
No service.

[^probe]: Live runs on 2026-11-28: agy `-p` twice and two interactive sessions at once, opencode
`debug agents` and `debug config` with and without `--standalone`, omp `-p` with `--add-dir`,
pi `-p` with and without `--no-context-files --no-skills`. Probe folders were removed afterwards.

# Addendum (2026-12-07): Project-scoped per-harness shims (Hybrid A)

To run different profiles per harness inside the same project using plain `claude`, `agy`, `opencode`, `omp`, and `pi` without changing global binaries:

- **Shared opt-in shim folder (`~/.ccp/bin/harnesses/`):** `ccp use <profile> --harness <h>` writes shared pass-through POSIX shims (`agy`, `opencode`, `omp`, `pi`) into `~/.ccp/bin/harnesses/`. Outside opted-in projects, that folder is **not** on `PATH`.
- **Project activation (`mise.local.toml` / `.envrc`):** `ccp use <profile> --harness <h>` sets `CCP_<HARNESS>_PROFILE` (`CCP_AGY_PROFILE`, `CCP_OPENCODE_PROFILE`, `CCP_OMP_PROFILE`, `CCP_PI_PROFILE`) and prepends `~/.ccp/bin/harnesses` to `_.path` in `mise.local.toml` (gitignored via `.git/info/exclude`, or `.envrc` when no mise file exists). `--harness claude` or `--local` sets `CLAUDE_CONFIG_DIR` in `mise.local.toml`.
- **Pass-through default & bypass:** When `CCP_<HARNESS>_PROFILE` is unset or `CCP_BYPASS=1` is set, the shim executes the real binary directly outside `~/.ccp/bin/harnesses/`. When `CCP_<HARNESS>_PROFILE` is set, it runs `ccp run "$CCP_<HARNESS>_PROFILE" -- "$real" "$@"`.
- **Env resolution & anti-recursion:** `ccp run -- <h>` resolves `CCP_<HARNESS>_PROFILE` when no positional `<profile>` or `--account` is passed. Both `ccp run` and `ccp doctor --probe` resolve binaries outside `~/.ccp/bin/harnesses/` (and `doctor` sets `CCP_BYPASS=1`) so explicit `ccp run <other> -- <h>` never loops back into a project shim.
- **`--clear` cleanup:** `ccp use --harness <h> --clear [--local]` removes the override env var and drops `~/.ccp/bin/harnesses` from `_.path` / `PATH_add` once no `CCP_*_PROFILE` entries remain in that file.

# Addendum (2026-12-09): Cascading workspace profile inheritance & global shims

To let plain `codex`, `agy`, `opencode`, `omp`, and `pi` automatically inherit a workspace's `ccp use <profile>` setting (`CLAUDE_CONFIG_DIR`) while still honoring per-harness overrides:

- **Precedence chain (`resolveEffectiveHarnessProfile`):**
  1. Per-harness override (`CCP_<H>_PROFILE` from `ccp use <p> --harness <h>`) — overrides only that harness.
  2. Workspace default (`CLAUDE_CONFIG_DIR` resolved via `CcpConfigDirProfile`) — inherited by all harnesses without a per-harness override.
  3. Global fallback (`~/.claude` symlink -> `default` or other active profile).
- **Global shims (`~/.ccp/bin/`):** `ccp init` and `ccp migrate` install/update pass-through shims for all 6 built-in harnesses (`claude`, `agy`, `codex`, `opencode`, `omp`, `pi`). For `opencode`/`omp`/`pi`, when neither `CCP_<H>_PROFILE` nor `CLAUDE_CONFIG_DIR` is set (or `CCP_BYPASS=1`), the shim executes the real binary directly without spawning `ccp`. For `claude`/`agy`/`codex`, `ccp run --profile-rule` also applies `profile.toml` account rules (`account`, `account_agy`, `account_codex`).
- **Migration hint:** When initialized `ccp` detects missing or outdated global shims on normal interactive CLI commands (excluding `init`, `migrate`, `run`, `hook-adapt`, `which`, `env`, `session`, and `--json`), `rootCmd.PersistentPostRun` prints a one-line `Hint: ... Run 'ccp migrate'` on stderr.
- **Anti-recursion:** `resolveOutsideHarnessShims`, `isCcpShimDir`, and `ccp doctor --probe` exclude both `~/.ccp/bin/harnesses/` and `~/.ccp/bin/`.
