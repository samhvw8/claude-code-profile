---
type: Decision
title: "Account is the sixth concept; the budget is seven for now"
description: "2026-11-18: the user-facing concept budget rises from five to seven, and Account becomes the sixth concept with a visible hordo account command (list and add; pool added 2026-11-23, remove added 2026-11-24). Extended 2026-11-20 with read-only display of unmanaged other logins."
tags: [decision, concepts, accounts, command-surface]
decided: 2026-11-18
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
---

# Decision

The budget of user-facing concepts is **seven**, "for now" (the user's words), up from five. Six
are in use: Hub, Profile, Settings Template, Source, Activation and **Account**
([core concepts](/product/core-concepts.md)). An eighth still requires removing one.

Account gets a visible command:

| Command | What |
|---|---|
| `hordo account` / `hordo account list [--json]` | Every account with its profile, email, 5-hour and weekly use, model-scoped weeks, age of the read and last use. With none, it prints how to add one. |
| `hordo account add <name> [<profile>] [--pool <p>]` | Creates the account folder for a profile (default: the current one). It starts logged out; `hordo run --account <name>` then `/login` logs it in once. An existing account is refused. |
| `hordo account remove <name> [--all] [--force]` (2026-11-24) | Deletes the account's login, or with `--all` the login and its data ([Remove](#remove-added-2026-11-24)). |
| `hordo account token <name> [--clear]` (2026-11-28) | Stores or deletes a Claude account's `claude setup-token` token, used only to run it on a profile it is not linked to ([account tokens](/decisions/account-tokens.md)). |
| `hordo account pool <name> <pool>\|--clear` (2026-11-23) | Sets or clears an existing account's pool ([account pools](/decisions/account-pools.md)). A subcommand, not a flag on `add`, because `add` refuses an account that already exists. |

Everything else in [accounts are an option of Activation](/decisions/accounts-as-activation-option.md)
stands: the account folder layout, `--account <name>|auto` on `run`, `session` and `env`, the
picker, the usage reads and `migrate --accounts`. Only its "no account concept or command" part
is replaced by this decision.

# Why

The first accounts release (v0.52.0) had no way to discover accounts. `ccp` help listed none of
the account flags (they sit on hidden commands), `ccp status` showed an Accounts table only when
an account already existed, and there was no command to list them. The user looked for an
account list and found nothing. The five-concept rule had pushed a real, user-visible thing
(a login you choose) into a flag, and the flag was invisible.

# Alternatives considered

- **Keep five concepts; show an empty Accounts section in `status` and a line in root help.**
  Cheaper on the budget, but the user chose a real command.
- **Make Account replace another concept.** None of the five is redundant with it.
- **`ccp account remove`.** Left out on 2026-11-18 because it must also delete the Keychain
  login (macOS) or `.credentials.json` (Linux) and refuse while a session runs on it. Added on
  2026-11-24 with those two rules ([Remove](#remove-added-2026-11-24)).

# Consequences

- `.claude/rules/01-project-identity.md`, `02-design-principles.md` and the
  [design principles](/engineering/design-principles.md) say seven (six in use).
- Earlier concepts that say "not a sixth concept" (bundles, output styles, omp) were judged
  against the old budget of five; they are still not concepts.

# Remove (added 2026-11-24)

`hordo account remove <name>` (alias `rm`) has two modes. The user chose the login-only mode as the
default (2026-11-24): the common need is to log a seat out, and the default must not delete agy
conversations.

| Mode | Deletes | Keeps |
|---|---|---|
| default (login only) | Only the login | The account folder, its binding and pool, and the agy data dir |
| `--all` (login + data) | The login, then `~/.hordo/accounts/<name>/`; for agy also `~/.gemini/antigravity-cli-hordo-<name>/` (or legacy `antigravity-cli-ccp-<name>/`) | Nothing |

- **The login** is the Keychain item `migration.KeychainServiceFor(accountDir, false)` on macOS,
  `<accountDir>/.credentials.json` on Linux, and `antigravity-oauth-token` for agy. It goes through
  the existing `migration.CredentialStore`; a missing login is not an error. `accountDir` is made
  absolute with `filepath.Abs`, as `hordo run` does, because Claude Code hashes that exact string (a
  relative `HORDO_DIR`/`CCP_DIR` would otherwise name another Keychain item). On macOS a
  `<accountDir>/.credentials.json` left by Claude Code is deleted as part of the login too.
- **Busy accounts are refused in both modes, and `--force` never skips that.** Remove takes the
  account's relink lock for both harnesses, and every `hordo run --account` start (agy too, since
  this change) holds that lock until its process runs, so a start and a remove never interleave.
  Claude: the Claude process scan (`accountBusy`). agy: `ProcessLister.AgyProcesses` (the same
  lister and the same walk of the process table as the Claude scan, one test seam) looks for a
  process whose `--app_data_dir` value ends in `antigravity-cli-hordo-<name>` or legacy `antigravity-cli-ccp-<name>` (any spelling: a trailing
  slash, `./`, `~/.gemini/...`, another letter case), or is an absolute path to the data dir. Both fail closed: a failed scan or a
  process whose arguments cannot be read counts as running. The check runs before the prompt and
  again right before the delete.
- **Confirmation.** It prints each path and the Keychain service name, then asks y/N. `--force`
  skips the question; with no terminal on stdin and no `--force` it refuses. `--json` needs
  `--force` and prints `{name, harness, mode, removed}`; `mode` is `all` or `creds-only`.
- **Order.** The login is deleted first; if that fails, nothing else is deleted. Then the agy data
  dir, and the account folder last: while the folder exists, a failed run can be repeated.
- **A symlinked account folder is refused.** `os.RemoveAll` would delete only the link and report
  the account removed.
- **The default mode also deletes hordo's saved usage read** (`.ccp-usage.json`), so `hordo account` does
  not show the old usage next to "not logged in". The email stays: it is in Claude Code's own
  `.claude.json`, which hordo never writes.
- **Known limit.** An agy session started by hand (not through `hordo run`) takes no lock; only the
  process scan sees it.
- An account with an unreadable binding is still removable (`profile.IsAgyAccountDir` tells the
  harness). A folder with no binding file, no `.claude.json` and an agy data dir is removed as agy.

Rejected: keeping the agy data dir by default (it leaves a folder with a live token), and a
separate `ccp account logout` command (a flag on `remove` is enough).

# Other logins (added 2026-11-20)

`hordo account` (text output only) also lists unmanaged logins under **Other logins (not accounts)**
when they exist: Claude global (`Claude Code-credentials` on macOS, `~/.claude/.credentials.json` on
Linux), Claude profile-dir logins (`Claude Code-credentials-<sha256(profileDir)[:8]>` /
`<profile>/.credentials.json`). Plain `agy` on macOS was listed too until 2026-11-28, when quota reads paused until `agy usage --json` shipped on 2026-12-09 ([agy accounts](/decisions/agy-accounts-file-token-mode.md)).

- **Read-only, never picked by `--account auto`, never in `status` or `--json`.** Adding unmanaged logins to `hordo status`
  would add extra `/api/oauth/usage` calls to a quick health check.
  Putting shared/global logins into `--account auto` would burn personal quota from a profile's accounts
  and race with plain sessions. Keeping `hordo account --json` as the managed-only array preserves
  callers that pass `.name` to `--account`.
- **Cached in `~/.hordo/state/usage/<key>.json` (`0600`).** Reads reuse the 5-minute fresh window and
  failure cache without writing inside profile folders (which may be dotfiles-linked, and a global
  profile can hold two Claude logins).
- **Footer hints by kind, never a blanket `hordo migrate --accounts`.** `AccountMigrator` refuses
  `agy` and migrates every profile at once (including the global login, logging out plain `claude`).
  Claude profile logins suggest `hordo migrate --accounts --dry-run` with that caveat.
- **Orphan Keychain items in `hordo doctor`.** On macOS, `hordo doctor` checks `security dump-keychain`
  (attribute-only, never `-d`) for `Claude Code-credentials-<8 hex>` items whose hash matches no
  profile dir, account dir, `~/.claude`, or their symlink-resolved targets. Each is an informational
  `WARN` (never `FAIL`, never deleted by `--fix`) because a `CLAUDE_CONFIG_DIR` outside hordo may be
  intentional.
