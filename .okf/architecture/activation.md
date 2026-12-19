---
type: Mechanism
title: Profile activation
description: How a profile becomes active — per project through env files, globally through the ~/.claude symlink, or per command.
tags: [architecture, activation, profiles]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: ccp-spec
    resource: "docs/ccp-spec.md (removed 2026-09-14 by the OKF migration)"
    title: ccp product specification
---

# Modes

| Mode | Command | Effect |
|------|---------|--------|
| Project (default) | `hordo use dev` | Detects `mise.toml`/`.envrc` and writes `CLAUDE_CONFIG_DIR` |
| Global | `hordo use quickfix -g` | `~/.claude` → `~/.hordo/profiles/quickfix` (relative symlink) |
| Override | env var | `CLAUDE_CONFIG_DIR` beats the symlink |
| Account | `--account <name>` or `--account auto` on `run`, `session`, `env`; `hordo use <name> --accounts` for a project folder | `CLAUDE_CONFIG_DIR` is `~/.hordo/accounts/<name>`, which links the profile but keeps its own Claude login; `auto` picks the account of the profile with the most plan limit left |

```bash
# mise (.mise.toml in the project root)
[env]
CLAUDE_CONFIG_DIR = "~/.hordo/profiles/quickfix"

# direnv (.envrc in the project root)
export CLAUDE_CONFIG_DIR="$HOME/.hordo/profiles/quickfix"

# one command
CLAUDE_CONFIG_DIR=~/.hordo/profiles/quickfix claude "fix the bug"
```

`hordo use -g` always targets `~/.claude` (`Paths.GlobalClaudeDir`), even inside a project that
sets `CLAUDE_CONFIG_DIR`. A global switch also mirrors the new profile into omp when the user
opted in ([profile switching](/features/omp/profile-switching.md)); project mode leaves omp alone.

# Accounts: one profile, several logins

Claude Code keeps one OAuth login per config folder (the Keychain entry is keyed by a hash of the
`CLAUDE_CONFIG_DIR` string; account info is `oauthAccount` in the folder's `.claude.json`). To run
one profile under several logins, `--account <name>` activates it through an account folder:

```bash
hordo run default --account work1 -- claude          # start Claude as work1
hordo run --account work1                            # the same: its own profile, claude by default
hordo run companyA --account auto                   # the companyA account with most limit left
eval "$(hordo env default --account work1)"          # export it in this shell
hordo env default --account work1 --format=mise      # write it into ./mise.toml
hordo session default --account work2                # a shell as work2
```

`~/.hordo/accounts/<name>/` holds `.ccp-account.toml` (the linked profile), its own `.claude.json`
(seeded once without `oauthAccount`), and absolute symlinks to every other profile entry. The
first `claude` run in a new account asks for `/login`. A Claude account is linked to one profile at a
time; `--relink` moves it, after its sessions are closed. With a token stored by `hordo account token
<name>`, `hordo run <other> --account <name>` runs it on another profile without a relink: `CLAUDE_CONFIG_DIR`
is `~/.hordo/state/token-runs/<name>/<other>` and `CLAUDE_CODE_OAUTH_TOKEN` carries the token, with no
claude.ai connectors ([account tokens](/decisions/account-tokens.md)); `env` and `session` never do this. An account may also name one pool:
`hordo run --account auto:<pool>` picks the pool's freest account from any profile and relinks a
Claude account only while no Claude Code process runs on it ([account pools](/decisions/account-pools.md)). `hordo which` prints
`<profile> (account <name>, from CLAUDE_CONFIG_DIR)`. Rationale and details:
[accounts decision](/decisions/accounts-as-activation-option.md).

`hordo use <profile> --accounts` in a project folder makes plain `claude` there pick the profile's
account with the most limit left: a shim in `.ccp/bin/claude` (on PATH through `mise.toml` or
`.envrc`, kept out of git through `.git/info/exclude`) runs `hordo run --account auto --or-profile`.
With no account logged in it runs on the profile.

`agy` accounts (`hordo account add <name> [<profile>] --harness agy`) run only through `hordo run`:
`hordo run --account <name>` defaults the command to `agy`, passes `--app_data_dir=antigravity-cli-hordo-<name>`
and `SSH_CLIENT="hordo 0 0"` plus `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1`, keeps `CLAUDE_CONFIG_DIR` set to the profile folder (any profile: the binding only names the default), refreshes merged
`settings.json`, and touches `.ccp-last-used`. `hordo run <profile> --account auto -- agy` picks among
the profile's `agy` accounts; with no command, `--account auto` starts `agy` itself when every candidate account is agy. `hordo env` and `hordo session` refuse `agy` accounts because shell
exports cannot carry the flag; see [agy accounts decision](/decisions/agy-accounts-file-token-mode.md).

# Parallel sessions

Different terminals can run different profiles through the env override, while the
`~/.claude` symlink stays the fallback.

# Loading a profile's CLAUDE.md and rules

Claude Code loads `CLAUDE.md` and `rules/` from the active config folder (`CLAUDE_CONFIG_DIR`,
else `~/.claude`) as user memory, so no flag is needed. Verified on Claude Code 2.1.327: a
`claude -p` run with only `CLAUDE_CONFIG_DIR` set listed the profile's `CLAUDE.md` and every
linked rule.

hordo used to print `alias claude='… claude --add-dir "$CLAUDE_CONFIG_DIR"'` and write
`CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1` ([anti-pattern](/anti-patterns/add-dir-profile-folder.md)).
Since Claude Code 2.1.326 every `--add-dir` folder needs workspace trust, and a "Yes, add it"
answer lasts one session. Trust is saved only when Claude Code starts in a folder (or a non-git
parent such as `~` is trusted), in the `.claude.json` of the config folder in use, and each
profile and account folder has its own. So the alias prompted on every start unless that file
already trusted the profile folder or a parent: `~/.claude.json` usually trusts `~`, a
profile's own `.claude.json` usually does not.

Remove the alias from shell configs: it causes the prompt. The env var alone does nothing
unless you pass `--add-dir` yourself; `hordo use` no longer writes it and, since 0.53.1, removes
an old `CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD` line from the `mise.toml` or `.envrc` it
updates. Set it yourself (outside those files) if you want `CLAUDE.md` loaded from folders you add.

`hordo config shell` prints the `hordo-use` function. Other entry points: `hordo session <profile>`
(a shell with the profile active), `hordo run <profile> -- <cmd>`, and `hordo auto` with
[`.hordo.yaml`](/reference/project-config.md).
