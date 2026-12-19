---
type: File Format
title: hordo.toml configuration
description: Global hordo configuration — default registry, registry settings, global account rules, and the auto-managed list of installed sources.
resource: internal/config/hordo_config.go
tags: [reference, config, sources]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: dev-reference
    resource: "docs/dev-reference.md (removed 2026-09-14 by the OKF migration)"
    title: Developer reference
---

# Schema

Location: `~/.hordo/hordo.toml` (with read-only fallback to legacy `~/.hordo/ccp.toml` when `hordo.toml` is absent). Generate defaults with `hordo config init` (`hordo init` writes it too).

```toml
default_registry = "skills.sh"   # or "github"

[github]
topics = ["agent-skills", "claude-code", "claude-skills"]
per_page = 10

[skillssh]
base_url = "https://skills.sh"
limit = 10

# Installed sources — managed by `hordo source` / `hordo install`
# Paths are relative to ~/.hordo/ for portability
[sources.'owner/repo']
registry = 'github'
provider = 'git'
url = 'https://github.com/owner/repo.git'
path = 'sources/owner--repo'
ref = 'main'
installed = ['skills/my-skill', 'agents/my-agent']
```

# hordo.lock

`hordo.lock` (read-only fallback to legacy `ccp.lock`) sits beside `hordo.toml` and holds what hordo resolved for each source. hordo writes it (`# Written by hordo: ...`);
sync it with `hordo.toml`. When `~/.hordo/hordo.toml` is a symlink (into a dotfiles repo), `hordo.lock`
goes beside the real file, so the pair is synced together (`config.HordoLockPath`).

```toml
version = 1

[sources.'owner/repo']
commit = 'abc123...'   # full git SHA; 'checksum' for an HTTP source
```

`hordo.toml` holds what you chose; `hordo.lock` holds the version. Neither file holds a timestamp,
so two machines with the same sources have the same bytes.

`commit` is a lock: `hordo install` with no arguments replays both files on a new machine — it
clones missing sources, checks each one out at `commit`, and recreates the shadow links for
`installed`. `hordo source update` moves `commit` forward; a failed checkout only warns and never rewrites it.
`commit` must be a full SHA, or sync ignores it. The lock needs a git source. `installed` lists
only shadows, by hub name; an item installed with `--clone` is a local item and is not listed
([decision](/decisions/shadow-source-items.md)).

A legacy `ccp.toml` written before `hordo.lock` (or `ccp.lock`) still carries `commit` (and an `updated` timestamp). hordo
reads that `commit` when the lock file has no entry for the source, and the next save writes `hordo.toml` / `hordo.lock` and drops `updated`. See [source system](/features/source-system.md) and
[bootstrap](/features/bootstrap.md).

# Project hordo.toml

A project can hold its own `hordo.toml` and `hordo.lock` (falling back read-only to legacy `ccp.toml` / `ccp.lock`) at its root (the git root, or `--dir`),
written by `hordo project install --link` ([decision](/decisions/project-linked-sources.md)).
Its first line is a marker comment (`# Sources linked into this project's .claude/ by 'hordo project install --link'.`); a `hordo.toml` without it belongs to something else and hordo neither reads nor writes it. Only `[sources]` appears; there is no `path` (the clone is always `~/.hordo/sources/<id>`) and
no registry settings. The lock has the global format.

```toml
[sources.'owner/repo']
registry = 'github'
provider = 'git'
url = 'https://github.com/owner/repo.git'
ref = 'main'
installed = ['skills/my-skill']   # links in <project>/.claude/
```

Both files are hand-editable, so loading refuses a source id that is not one directory under
`sources/`, a `url` or `ref` that starts with `-`, and an `installed` entry that is not a
plain `type/name`. Removing the last source removes both files.
