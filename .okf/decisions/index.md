# Decisions

Settled choices with their rationale. Do not re-open one without a user request; supersede it with a new decision instead.

# Architecture and product

* [Rebrand claude-code-profile (ccp) to Harness Ordo (hordo)](rebrand-harness-ordo.md) - 2026-12-19: Rebrand to `harness-ordo` / `hordo` at v0.73.0 (`~/.hordo/`, `hordo.toml`, `HORDO_*`, `plugins/hordo/`) reflecting six-harness runtime management and Hook IR, with idempotent `hordo migrate` and read-only `CCP_*`/`ccp.toml` fallback.
* [Harness profile management](harness-profile-management.md) - 2026-12-07: Core Option A accepted and implemented — per-session render folders, `hordo run` isolation (`agy`, `opencode`, `omp`, `pi`), `pi 1.8.0 --agent-dir`, output style switching (`hordo profile style`, `hordo run --style`, `agy` `/output-style`), `hordo doctor --probe`, TOS-safe zero-binary-modification boundary, and remaining roadmap.
* [Account tokens: run a Claude account on profiles it is not linked to](account-tokens.md) - 2026-11-28: An optional 'claude setup-token' token per Claude account, in a secret store hordo owns; hordo run (and pooled picks of busy members) use it only on a profile the account is not linked to, through a token-run folder, without relinking.
* [A profile's account rule](profile-account-rule.md) - 2026-11-26: hordo account use binds <name>, auto or auto:<pool> to a profile's profile.toml; the global shim ~/.hordo/bin/claude runs plain claude on it wherever the profile loads; deprecates ccp use --accounts.
* [Linked project installs use a machine-local project hordo.toml](project-linked-sources.md) - 2026-11-25: hordo project install --link links source items into a project's .claude/ and records the source in <project>/hordo.toml and hordo.lock, kept out of git, not in ~/.hordo/hordo.toml.
* [Account pools: auto:<pool> picks across profiles](account-pools.md) - 2026-11-23: An account names at most one pool; --account auto:<pool> picks across profiles, hordo run relinks a free Claude account (process scan plus flock), env and session never relink.
* [Shared MCP servers: a profile mcp.json passed with --mcp-config](profile-mcp-file.md) - 2026-11-23: profiles/<name>/mcp.json reaches every account through hordo run's --mcp-config=<file>; hordo never writes .claude.json and only reports servers added on one account.
* [Account is the sixth concept; the budget is seven for now](account-concept.md) - 2026-11-18: The concept budget rises from five to seven and Account becomes a concept with a visible hordo account command (list, add, since 2026-11-23 pool, and since 2026-11-24 remove); the --account mechanism is unchanged.
* [Accounts are an option of Activation](accounts-as-activation-option.md) - 2026-11-17: One profile runs under several Claude logins through account folders chosen with --account, or --account auto for the one with the most plan limit left; supersedes the per-profile API key decision.
* [v0.28 simplification: flat profiles](v0-28-simplification.md) - Profiles are flat — no engine/context composition layers; the hub is the sharing mechanism.
* [API keys are per-profile](api-keys-per-profile.md) - Deprecated, superseded by accounts as an Activation option. API keys live in each profile; there is no shared account or credentials layer.
* [Complete settings templates, not fragments](complete-settings-templates.md) - A settings template is a whole settings.json; hooks are overlaid from hub hooks.
* [A machine-local snapshot tells settings edits from input changes](settings-snapshot.md) - hordo records what it last wrote to settings.json under ~/.hordo/state, so regeneration keeps edits but applies template and fragment changes.
* [All data directories are always shared](data-sharing-always-shared.md) - Runtime data directories are always symlinked to profiles/shared, with no per-type configuration.
* [Hub remove offers copy-to-profile](hub-remove-copy-to-profile.md) - Removing a hub item used by profiles offers copy / delete / cancel instead of a destructive yes/no.
* [Bundles are atomic composite hub items](bundles-atomic-composite.md) - A bundles hub item type groups coupled items that link and remove as one unit, without becoming a sixth concept.
* [Command surface: about 18 visible commands](command-surface.md) - Keep roughly 18 visible commands and hide power-user commands.
* [Source items are shadows, not copies](shadow-source-items.md) - A hub item installed from a source is a symlink into the source clone; hordo.lock pins each source's commit; --clone is the only way to get an editable copy.

# Other harnesses

* [codex harness integration and file-backed multi-account isolation](codex-harness-and-accounts.md) - 2026-12-09: Built-in `codex` harness mirrors profiles via `CODEX_HOME`, never mutates global `config.toml` on sync, injects MCP in isolated renders, isolates accounts via `auth.json` symlink + `cli_auth_credentials_store = "file"`, and selects pools by LRU.
* [pi: merge CLAUDE.md and rules into AGENTS.md from an embedded built-in manifest](pi-merged-context-and-builtin-manifests.md) - 2026-12-04: `[context] mode = "merge"` writes `CLAUDE.md` + harness-filtered rules into `AGENTS.md` through the copy ledger (upgrading hordo/ccp symlinks only), `pi.toml` lives under `//go:embed harnesses/*.toml` with anti-shadowing, and `prompts/` command linking was verified against `pi` 1.8.0.
* [agy: hooks, commands and MCP servers travel in a plugin hordo owns](agy-hooks-commands-plugin.md) - 2026-11-29: hordo agy sync writes plugins/hordo/: the profile's Claude Code hooks, unchanged, run through 'hordo hook-adapt' (Claude Code's hook contract is the shared form), its commands as skills, and the mcp.json servers agy does not already have (mode 0600); supersedes "hooks and commands are not mirrored".
* [Custom harness plugins use TOML manifests or JSON exec plugins](harness-plugins-toml-and-exec.md) - 2026-11-22: Hybrid non-JS harness extensibility (superseded/removed in v0.72.0 `thanos-lego-bricks` refactor in favor of `internal/harness`).
* [agy accounts use file token mode](agy-accounts-file-token-mode.md) - 2026-11-20 (updated 2026-12-09): Account bindings gain harness = "agy"; each agy account runs with --app_data_dir, SSH_CLIENT and AGY_CLI_FORCE_FILE_TOKEN_STORAGE, merged settings.json; since 2026-12-09 reads live quota via official 'agy usage --json'.
* [agy: converted copies, skill links, GEMINI.md](agy-copies-links-and-gemini-md.md) - Why hordo agy sync converts agents and rules, links skills and CLAUDE.md, writes the output style to GEMINI.md, and (until 2026-11-29) mirrored no hooks or commands.

# omp integration (oldest first)

* [Brainstorm outcome: link only what omp loads](omp-link-only-what-omp-loads.md) - The first omp design — a single loadability predicate gating links, additive follow, and the refused alternatives.
* [Adversarial review round](omp-adversarial-review-round.md) - The first external review's High findings were fixed; state-file ownership and a linked-plugin migration were declined.
* [Round 3: rules travel in RULES.md](omp-rules-travel-in-rules-md.md) - Rules are never linked into omp; RULES.md carries all of them, and loadability predictions only produce notes.
