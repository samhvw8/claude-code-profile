---
type: Decision
title: "agy accounts use file-based token storage with --app_data_dir, SSH_CLIENT and the force variable"
description: "2026-11-20 (updated 2026-12-09, rebranded 2026-12-19): Account bindings gain harness = \"agy\" (default claude). Each agy account runs in ~/.gemini/antigravity-cli-hordo-<name>/ (legacy antigravity-cli-ccp-<name>/) with SSH_CLIENT and AGY_CLI_FORCE_FILE_TOKEN_STORAGE set, and merged settings passed via --settings. Since 2026-12-09 (agy 1.5.27), hordo reads live quota via 'agy usage --json' and supports global ~/.hordo/bin/agy account rules via 'hordo account use --harness agy'."
tags: [decision, agy, accounts, activation]
decided: 2026-11-20
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: agy-auth-re
    resource: research/261119-agy-accounts/agy-auth-re.md
    title: agy 1.5.11–1.5.13 auth and quota reverse engineering and live verification
  - id: agy-issue-1045
    resource: https://github.com/google-antigravity/antigravity-cli/issues/1045
    title: antigravity-cli issue 1045 (an ACP client reports Google's answer on outside /usage calls)
  - id: google-forum-203283
    resource: https://discuss.ai.google.dev/t/203283
    title: Google AI developers forum thread 203283
  - id: orca-50137
    resource: https://github.com/stablyai/orca/pull/50137
    title: Orca PR 50137, which removed its agy usage read
---

# Decision

Account bindings in `.ccp-account.toml` gain `harness = "agy"`; absent means `"claude"`. Each
`agy` account keeps its hordo metadata in `~/.hordo/accounts/<name>/` (`.ccp-account.toml`,
`.ccp-usage.json`, `.ccp-last-used`, with **no symlinks**) and its Antigravity state in
`~/.gemini/antigravity-cli-hordo-<name>/` (derived by `profile.AgyAppDataDirName`; `LegacyAgyAppDataDirName` matches legacy `antigravity-cli-ccp-<name>/`).

`profile.AgyLaunch` always returns `--app_data_dir=antigravity-cli-hordo-<name>`, `SSH_CLIENT=hordo 0 0`
and `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` together ([why](#the-force-variable-2026-11-28)):

- `hordo account add <name> [<profile>] --harness agy` creates both folders (it only validates the
  main `settings.json`; it writes no settings into agy's data dir).
- `hordo run --account <name>` defaults to `agy`, inserts `--app_data_dir=...` immediately after the
  executable, sets `SSH_CLIENT=hordo 0 0` and `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1`, keeps `CLAUDE_CONFIG_DIR` on the profile folder (the one
  named, else the bound one),
  passes `--settings=<session settings>` (below), and touches `.ccp-last-used`. `--account auto` derives the candidates'
  harness from the command basename (`agy` vs everything else); with no command, see
  [harness detection](#harness-detection-for-auto-2026-11-24).
- `hordo env` and `hordo session` refuse `agy` accounts because shell/mise/direnv exports cannot pass
  `--app_data_dir`. `hordo use --accounts` stays Claude-only.
- Before each run, hordo writes `~/.hordo/state/agy-settings/<name>.json` (`0600`, hordo's own file):
  `~/.gemini/antigravity-cli/settings.json` plus the account's extra items in `permissions.allow`,
  `permissions.deny`, `permissions.ask` and `trustedWorkspaces`, read from the account's
  `settings.json`. agy gets it with `--settings`, which applies it for the session and never saves
  it ([below](#session-settings-and-profile-content-2026-11-28)). Without a main file there is no
  session file and no flag. A `--settings` given after `--` is refused, like `--app_data_dir`.
- Sign-in (`internal/accountusage`): an agy account counts as signed in when
  `antigravity-oauth-token` exists and is non-empty. Since 2026-12-09 (superseding the
  2026-11-28 no-usage decision), `hordo` reads live quota via `agy [--app_data_dir=...] usage --json`
  and falls back to LRU (`.ccp-last-used`) if unavailable.

# Official `agy usage --json` quota restored (2026-12-09, agy 1.5.27)

Antigravity CLI 1.5.27 added the built-in `agy usage --json` command, removing the need for
unsupported `-p /usage` prompts (`antigravity-cli#1045`). Because `agy usage --json` is an
official subcommand that reads account quota cleanly and returns `Error: Please sign in...` when
signed out:

- `internal/accountusage` restores `ReadAgy` (`fetchAgy` invoking `ResolveRealBinary("agy")` with
  `--app_data_dir=antigravity-cli-hordo-<name> usage --json`, `HORDO_BYPASS=1`, cached in
  `.ccp-usage.json` under the TTL).
- `ReadOtherLogins` includes un-managed plain `agy` (`OtherKindAgyPlain`) by running `agy usage
  --json` without `--app_data_dir` when plain Antigravity credentials exist.
- `Pick` selects `--account auto` / `auto:<pool>` for `agy` using lowest 5h/7d quota utilization
  first, breaking ties and missing-quota states by oldest `.ccp-last-used`.
- `hordo account use <name|auto|auto:<pool>> --profile <p> --harness agy` stores `account_rules` in
  `hordo.toml` (for `-g`) or `account_agy` in `profile.toml` and maintains the `~/.hordo/bin/agy` shim.

# No agy usage reads (2026-11-28, superseded 2026-12-09 by `agy usage --json`)

# Session settings and profile content (2026-11-28)

**Settings.** Until now ccp wrote the merged settings into `~/.gemini/antigravity-cli-ccp-<name>/settings.json`
before each run. agy owns that file and rewrites it (fact 6), and ccp does not write into files
another program owns. agy 1.5.19 has a public flag, `--settings`, documented as "Settings for this
session only, never saved: a JSON object of settings.json keys, inline or as a file path". So ccp
writes the same merge to its own `~/.ccp/state/agy-settings/<name>.json` and passes it with that
flag. `ccp account remove --all` deletes the file. Verified by hand on 1.5.19: a file path is read,
a missing file or invalid JSON stops agy with a clear error, and a valid file runs normally.
agy also refuses a key it does not know (`--settings: unknown setting "$schema"`), so ccp drops
top-level keys that start with `$` from the session file. A live `ccp run --account <agy> -- -p`
then ran on its bound profile and on another one (with the warning), and left the account's
`settings.json` unchanged. Those runs used the Keychain login, not the account's own: see
[the force variable](#the-force-variable-2026-11-28). A key that a later agy no longer knows would stop the
run with that same error.
Whether `--settings` replaces a key or merges into it is not verified. The merged file holds both
lists either way.

**Profile content.** agy reads skills, rules, agents, `AGENTS.md` and `GEMINI.md` only from the
shared `~/.gemini/config/` (fact 3), and `ccp agy sync` fills it with one profile. So
`ccp run P --account X -- agy` gets the account and `CLAUDE_CONFIG_DIR` of P, but another profile's
content when the shared config holds that profile. `AgySync` now records the profile it mirrored
(`profile` in `~/.ccp/state/agy.json`). When that profile is not P, `ccp run` prints
`ccp: agy loads skills, rules and agents from ~/.gemini/config, which holds profile A, not P; run
'ccp agy sync P' to switch it (every agy session sees the change)` and still runs. It does not
refuse: the login is the part the account gives, and refusing would undo "any profile" (below).
A state from before this record prints nothing until the next sync.

Options for true per-run content were compared on 2026-11-28 (`--add-dir` with a ccp-made profile
folder, the hidden `--gemini_dir`, a fake `HOME`, a mount or FUSE view, `.agents/` in the repo, a
guarded global sync). Live test on agy 1.5.19 in `-p` mode: `agy --add-dir <abs dir>` loaded all
five parts from that folder (`AGENTS.md`, `GEMINI.md`, `.agents/rules/` with `trigger: always_on`,
`.agents/skills/<name>/SKILL.md`, `.agents/agents/<name>.md`) with no trust prompt, and listed the
folder as a workspace folder. Not built yet: the folder becomes part of the agent's workspace, and
interactive trust is not tested. Upstream issue #1784 (open) asks to make `--gemini-dir` public.

# The force variable (2026-11-28)

Since agy 1.5.16 ("when your login Keychain is unlocked, `agy` now reuses it and falls back to
file-based token storage when locked"), `SSH_CLIENT` no longer selects the file token on macOS.
On agy 1.5.19 a `ccp run --account <name>` session logged `keyringAuth: loaded token`, showed the
Keychain login, and never touched the account's `antigravity-oauth-token`: every agy account ran on
the one Keychain login, and picking by least recent use spread nothing.

`AgyLaunch` now also returns `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` (an env var in the agy binary;
`profile.AgyForceFileTokenEnv`). `SSH_CLIENT=ccp 0 0` stays for agy before 1.5.16. Verified on
1.5.19 with the Keychain unlocked: a `ccp run --account <name>` session logs "Using file-based token
storage because AGY_CLI_FORCE_FILE_TOKEN_STORAGE is set", loads and refreshes the account's own
token file, and signs in as another Google account than the Keychain one. The same holds for a
launch that adds a per-session folder (`--gemini_dir`, a relative `--app_data_dir` and `--settings`).

`ccp doctor` prints a note for an agy account whose login file is more than two hours older than
its last start through ccp (`agyStaleLoginNote`: two modification times, the file is never read).
agy refreshes an hourly token when it starts on the account's own login, so such a start ran on
another login. One start with the fixed ccp clears the note. Not verified: Linux, agy before 1.5.16,
and a locked Keychain (file storage is agy's fallback there).

# No agy usage reads (2026-11-28)

ccp no longer runs `agy -p /usage`, for agy accounts or for the plain agy login. An ACP client
reports in antigravity-cli issue #1045 that Google said read-only `agy -p /usage` calls from outside
clients are not supported under consumer plans (Google AI developers forum thread 203283), and there
are reports of accounts being flagged.[^agy-issue-1045][^google-forum-203283] `agy acp` gives no plan
quota either, so there is no supported replacement. Orca removed its read the same way
(stablyai/orca PR #50137).[^orca-50137]

- `--account auto` and `auto:<pool>` rank agy accounts with no usage, so `accountusage.Pick`
  falls back to the signed-in account ccp started least recently (`.ccp-last-used`). Signed-out
  ones are never picked, and the "sign in once with 'ccp run --account <name>'" error stays.
  Harness detection for `auto` is unchanged.
- An old `.ccp-usage.json` in an agy account folder is ignored, never shown as live usage;
  `ccp account remove` still deletes it.
- `ccp account` and `ccp status` show `-` for agy usage and one line `agy accounts: no usage read
  for agy; picked by least recent use`. The plain agy login is no longer listed under Other logins.
- Launching agy with `ccp run --account` is unchanged.

Rejected: `agy acp` (no quota in it) and keeping the read behind a flag (it is the call Google
says is unsupported).

# Any profile (2026-11-23)

An agy account shares nothing with the profile folder (no links, its own data dir), so it runs on
**any** profile. Running it with a profile other than its bound one needs no `--relink` and does
not rewrite the binding; the binding's profile is only the **default** used when no profile is
named (a missing default falls back to the current profile, an error when there is none).
`--relink` still rebinds explicitly. `ccp profile delete` no longer refuses for agy accounts
bound to the profile and prints a note instead. A binding still needs a non-empty profile. Pooled
picks (`--account auto:<pool> -- agy`) take agy members from every profile
([account pools](/decisions/account-pools.md)).

# Unbound agy accounts (2026-12-16)

Supersedes the non-empty `profile` requirement above (`IsProfilelessHarness` in `internal/profile/accounts.go`):

- `ccp account add <name> --harness agy` creates an **unbound** account (`profile` omitted in
  `.ccp-account.toml`, zero profile argument allowed or required, even with zero profiles on disk).
- Legacy `.ccp-account.toml` files that still contain `profile = "<p>"` with `harness = "agy"` are
  normalized to `Profile = ""` on read for zero-friction upgrade and trigger zero doctor notes or
  `ccp profile delete` notices.
- `RelinkAgyAccount` and `relinkAgyAccountDir` are removed; `--relink` on `agy` returns a
  Claude-only error, and `ccp run --account <name>` / `ccp run --account auto -- agy` work both
  with an active/named profile and profileless (`p == nil`, launching directly with `--app_data_dir`
  and `--settings`).
- Plain `--account auto -- agy` selects across all `agy` accounts (`AccountsByHarness`), while
  `--account auto:<pool>` continues to filter by pool.

# Harness detection for auto (2026-11-24)

A named account always started its own harness. `ccp run --account auto` and `auto:<pool>` now do
the same in one case: when the user gave **no command** and **every readable candidate account**
(the pool's members, or the accounts bound to the profile) is agy, `ccp run` starts `agy` and
prints `ccp: every account of <pool X | profile Y> is agy; starting agy`. Mixed, all-Claude and
empty sets stay on `claude`. `--or-profile` turns detection off: its fallback runs the command on
the profile itself, and a bare `agy` there would use the shared agy login. An explicit command
(`-- claude`, `-- agy`) is never changed, so
the `use --accounts` shim (which passes the real `claude`) behaves as before.

Words after `--` that start with `-` are not a command: they are arguments for the default command
(`ccp run --account agy1 -- --model x` runs `agy --model x`; with no account, `claude`). The command
then counts as not given, so the detection above applies. Before this, the first flag was read as
the command name and always failed. On a mixed set `claude` starts and gets the flags.

Rejected: picking the freest account across both harnesses. The program that starts would then
change from run to run with the quota, and Claude Code and agy are not interchangeable.

# Verified facts (agy 1.5.13)[^agy-auth-re]

1. `agy` stores its Google login in a single macOS Keychain item (`gemini`/`antigravity`) across all
   processes; no flag or env var selects another Keychain item.
2. (agy before 1.5.16, or a locked Keychain; see [the force variable](#the-force-variable-2026-11-28).) When `SSH_CLIENT` (or `SSH_CONNECTION`/`SSH_TTY`) is set, `agy` bypasses the Keychain and stores
   the token at `<appDataDir>/antigravity-oauth-token` (`0600`).
3. Hidden flag `--app_data_dir=<name>` (relative under `~/.gemini`) moves `appDataDir` while leaving
   shared config (`~/.gemini/config`) shared.
4. Running `agy` with `SSH_CLIENT` and separate `--app_data_dir` values keeps multiple Google logins
   isolated concurrently; a keyring-mode run in the same `appDataDir` can purge the file token on
   refresh (agy issue #1514).
5. `agy --app_data_dir=<name> -p "/usage" --output-format json` returns quota groups and buckets in
   about 3s when signed in, but hangs ignoring `--print-timeout` when signed out. (ccp no longer
   makes this call, see above.)
6. `agy` writes `settings.json` via atomic rename, replacing symlinks on first write.
7. Setting `SSH_CLIENT` does not interfere with `harness-ops` (`termctl` reads no `SSH_*` vars).

# Alternatives rejected

- **Swapping the shared Keychain item** (e.g., `XiaoXioe/antigravity-cli-multi-account`,
  `PrimeFox59/agy-resilience-toolkit`): a running `agy` session holds its token in memory and writes
  it back on hourly refresh, silently reverting the swap.
- **`HOME` per account** (with its own Keychain): relocates config and credentials for every child
  tool `agy` spawns (`git`, shells, MCP servers).
- **ADC / API keys**: switches billing away from the subscription plan.

# Known limits

- Conversations, history, and MCP sign-ins live inside `~/.gemini/antigravity-cli-hordo-<name>/` (or legacy `antigravity-cli-ccp-<name>/`), so
  `agy -c` continues only within one account.
- `SSH_CLIENT` and `AGY_CLI_FORCE_FILE_TOKEN_STORAGE` are inherited by every child command `agy` runs.
- Depends on undocumented `agy` flags and behavior (`--app_data_dir`, SSH file-token trigger,
  `/usage` JSON schema); upstream issue `#1610` tracks official multi-account support.

[^agy-auth-re]: `research/261119-agy-accounts/agy-auth-re.md` and live verification on agy 1.5.13.
[^agy-issue-1045]: https://github.com/google-antigravity/antigravity-cli/issues/1045, as cited in the task brief on 2026-11-28 (not fetched here).
[^google-forum-203283]: https://discuss.ai.google.dev/t/203283, as cited in issue #1045 (not fetched here).
[^orca-50137]: https://github.com/stablyai/orca/pull/50137, as cited by the user (not fetched here).
