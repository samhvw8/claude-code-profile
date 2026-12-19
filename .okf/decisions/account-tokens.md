---
type: Decision
title: "Account tokens: run a Claude account on profiles it is not linked to"
description: "2026-11-28: A Claude account may also hold a 'claude setup-token' token in a secret store ccp owns. ccp run uses it only to run the account on a profile it is not linked to, through a token-run folder, without relinking; the folder login keeps usage reads and claude.ai connectors."
tags: [decision, accounts, activation, tokens]
decided: 2026-11-28
generated: { by: claude-code/claude-opus-5-5, at: 2026-11-28T01:00:00Z }
---

# Decision

Hybrid option B. A Claude [account](/decisions/account-concept.md) keeps its folder login: that
login still reads plan usage and still runs on the profile the account is linked to, with
claude.ai connectors. A **token** is an optional extra per Claude account: a `claude
setup-token` token (scope `user:inference`, valid one year, no refresh). It is used **only** to
run the account on a profile it is not linked to. A token is an attribute of an Account, not a new
concept: the budget stays at six of seven.

## Storing it: `ccp account token <name> [--clear]`

- Claude accounts only (agy accounts already run on any profile).
- The token is read from stdin when stdin is not a terminal, else from a prompt that does not
  echo. It is never taken as an argument. It is trimmed and must start with `sk-ant-oat` and be
  one word; errors never quote the input.
- It goes into a secret store ccp owns, never a file in a synced folder, argv, a log, an error or
  `.ccp-account.toml`:
  - macOS: Keychain item `ccp-account-token-<name>` (account `ccp`) through
    `migration.KeychainStore` in stdin-only mode (`NewStdinOnlyKeychainStore`): a write too long
    for `security -i` fails instead of falling back to argv.
  - elsewhere: `<accountDir>/.ccp-token`, mode 0600, written atomically (`migration.FileStore`).
    A symlink there is refused. Its `.ccp-` name keeps it out of every link.
- The binding records `token_created = "YYYY-MM-DD"`; the token expires 365 days later. The
  binding is the index: a run reads the store only when `token_created` is set, and a failed
  binding write deletes the stored token again.
- `--clear` deletes the token and the field. Both writes happen under the account's relink lock.
- ccp cannot check which claude.ai account a token belongs to: the command prints that the user
  must create it with `claude setup-token` while the browser is signed in to the same account.

## Running it: `ccp run` only

For a named Claude account linked to another profile, without `--relink`, and with a token:

1. Under the account's lock, the binding is read and the expiry checked. Past it:
   `token of account X expired on <date>; create a new one with 'claude setup-token' and store it
   with 'ccp account token X'`. Within 14 days: a stderr warning, then the run.
2. The **token-run folder** `<hordo>/state/token-runs/<account>/<profile>/` is built by the same
   code as an account folder (`linkProfileEntries`, shared with `LinkAccount`): its own
   `.claude.json` seeded once from the profile state without `oauthAccount` and never
   overwritten, absolute links to every other profile entry, the same skip list, stale links
   pruned. It has no `.ccp-account.toml`. The account folder and its links are not touched.
3. The child gets `CLAUDE_CONFIG_DIR=<token-run folder>` and `CLAUDE_CODE_OAUTH_TOKEN=<token>`
   in its environment only (`profile.WithEnv`), plus the profile `mcp.json` as usual. stderr:
   `ccp: account X is linked to profile A; running on profile P with its token (no claude.ai
   connectors)`. The account's `.ccp-last-used` is touched; the lock is held until the process
   starts.

Otherwise:

- **No token:** today's error plus `or store a token with 'ccp account token X' to run it on
  other profiles while it stays linked`.
- **Already linked to P:** a normal folder run; the token is not used.
- **`--relink`:** today's behavior.
- **Every account run drops an inherited `CLAUDE_CODE_OAUTH_TOKEN`** (from a token-run session or
  a shell export): it would override the account's own login.
- **`--or-profile` inside a token run** (the shim started from such a session) keeps the
  token-run folder and the token it already has, as it keeps an account folder.
- **`ccp env` and `ccp session` never use tokens**: they would write the token into a shell or a
  file that outlives the command.

## Pools

In `choosePooledClaude`, a member linked to another profile that is busy is still dropped, unless
it has an unexpired token: then it stays a candidate in token mode, with usage still read from its
folder login. An idle member relinks as before (it keeps connectors). `claimPooled` re-checks
under the lock as before and, for a busy member with a token, builds the token run instead of
relinking. The pick line names it: `ccp: account ca2 (pool company, token run, linked to companyA,
5h 10%)`. See [account pools](/decisions/account-pools.md).

## Elsewhere

- `ccp account` shows a TOKEN column (`-`, `expires <date>`, `expired <date>`, `invalid`) and
  `"token"` in JSON; it reads the binding only, never the secret store.
- `hordo account remove` deletes the token in both modes (it is a login) and clears
  `token_created` in login-only mode. With `--all` it also deletes
  `<hordo>/state/token-runs/<name>/` and, on macOS, any Claude Code Keychain item keyed by a token-run
  folder path. A Claude Code process whose `CLAUDE_CONFIG_DIR` is one of the account's token-run
  folders makes the account busy, so remove refuses as today.
- `ccp which`, `ccp profile list` and `Manager.GetCurrent` map a token-run folder to its profile
  and account (`ConfigDirProfile`, `CcpConfigDirProfile`). `ccp doctor` counts token-run folders as
  known config folders, so their Keychain items are not reported as orphans.
- `RefreshAccounts` also relinks existing token-run folders of a changed profile.

# Invariants

- ccp launches only the unmodified `claude`.
- Credentials never leave the machine: no sync, dotfiles, upload or logs.
- Sign-in only through Anthropic's own flow: ccp builds no OAuth flow; the user runs
  `claude setup-token`.
- ccp itself calls only the usage endpoint and never sends model requests.
- Accounts are one person's own logins (a usage note, not a check).

# Why

An account folder is linked to one profile, and `ccp run P --account X` refused when X was linked
elsewhere ("close its Claude sessions, then rerun with --relink"). The user wants one login on two
profiles at the same time. A token is not keyed by a folder, so it can run in a second folder
without moving the first; keeping the folder login keeps what tokens lack.

# Alternatives rejected

- **Token-only accounts.** They lose claude.ai connectors and the usage reads (the usage endpoint
  needs the OAuth login of the folder).
- **One folder per account and profile pair, with copied Keychain items.** That writes into Claude
  Code's own storage, and refresh-token rotation in one copy breaks the others.

# Known limits

- Token runs have no claude.ai connectors and no Remote Control.
- `/status` may show the profile's login: the seed drops `oauthAccount`, but Claude Code may show
  cached account data.
- OAuth MCP servers may need a sign-in per token-run folder (not verified).
- The token sits in the child's environment, so every subprocess of the session can read it.
- A token-run folder of a renamed or deleted profile stays until `ccp account remove --all`.
- Not verified against a live Claude Code: tests use fakes only.
