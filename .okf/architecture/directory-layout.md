---
type: Filesystem Layout
title: The ~/.hordo directory layout
description: What lives under ~/.hordo — hub, store, sources, profiles, shared data — and how each class of data is shared.
tags: [architecture, filesystem, hub, profiles]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: dev-reference
    resource: "docs/dev-reference.md (removed 2026-09-14 by the OKF migration)"
    title: Developer reference
  - id: ccp-spec
    resource: "docs/ccp-spec.md (removed 2026-09-14 by the OKF migration)"
    title: ccp product specification
---

# Tree

```
~/.hordo/
├── bin/                        # Global pass-through shims (claude, agy, codex, opencode, omp, pi)
├── hub/                        # Single source of truth, human-configurable
│   ├── skills/<name>/SKILL.md
│   ├── agents/<name>.md
│   ├── hooks/<name>/           # hooks.json + scripts/ (see hooks format)
│   ├── rules/<name>.md
│   ├── commands/
│   ├── settings-templates/<name>/settings.json
│   └── bundles/<name>/         # bundle.yaml + member dirs
├── store/                      # Shared downloadable resources
│   └── plugins/
│       ├── marketplaces/
│       ├── cache/
│       ├── known_marketplaces.json
│       └── install-counts-cache.json
├── sources/                    # Cloned source repositories
├── profiles/
│   ├── shared/                 # Shared runtime data: tasks/, todos/, paste-cache/, projects/
│   └── <name>/                 # One profile = one complete Claude Code config dir
│       ├── profile.toml        # Manifest
│       ├── CLAUDE.md
│       ├── settings.json       # Generated
│       ├── settings-fragment.json   # Captured edits (hordo profile capture)
│       ├── mcp.json            # Optional shared MCP servers; hordo run passes --mcp-config=<it> (0600, not in git)
│       ├── skills/ agents/ hooks/ rules/ commands/  # Relative symlinks → hub
│       ├── plugins/
│       │   ├── marketplaces → store/plugins/marketplaces
│       │   ├── cache → store/plugins/cache
│       │   └── installed_plugins.json   # Per profile
│       └── tasks/ todos/ … → shared/
├── accounts/<name>/            # Account folder: a CLAUDE_CONFIG_DIR with its own login (--account)
│   ├── .ccp-account.toml       # profile = "<linked profile>", optional harness, pool, migrated_from, token_created
│   ├── .ccp-token              # Account token (0600), only where there is no Keychain (macOS: Keychain item)
│   ├── .claude.json            # Own state and oauthAccount; seeded once, never overwritten
│   ├── .ccp-usage.json         # Last plan-usage read (and last failed try), for --account auto
│   ├── .ccp-last-used          # Touched when hordo starts the account (least-recently-used fallback)
│   ├── .ccp-relink.lock        # flock held while hordo run/env/session or 'account pool' links the account (released once the process starts)
│   └── <entry> → profiles/<profile>/<entry>   # Absolute symlinks to every other profile entry
├── state/
│   ├── project-links.toml      # Project roots with hordo project install --link links; machine-local
│   ├── settings/<profile>.json # What hordo last wrote to each settings.json; machine-local
│   ├── render/<harness>/<key>/ # Content-addressed immutable per-session renders (hordo run)
│   ├── agy-hooks/<conversation>.ctx    # Context a tool hook left for agy's next model call (hordo hook-adapt); deleted when handed over
│   ├── agy-settings/<account>.json     # Session settings for an agy account run (main agy settings + the account's list items), passed with --settings
│   ├── token-runs/<account>/<profile>/ # Token-run folder: CLAUDE_CONFIG_DIR of an account run with its token on another profile (own .claude.json, links to the profile; no binding, no secret)
│   └── usage/<key>.json        # Cached usage of unmanaged logins (0600, 5m window); machine-local
├── hordo.toml                  # Config + installed sources (read-only fallback to ccp.toml)
└── hordo.lock                  # Resolved source commits/checksums (read-only fallback to ccp.lock)

~/.claude → .hordo/profiles/<active>   # Global activation symlink (relative)
```

Symlinks are relative so a profile tree survives being synced to another machine.

# Data classification

| Type | Category | Location | Sharing |
|------|----------|----------|---------|
| Hub items (skills, agents, hooks, rules, commands, output styles) | Human config | `~/.hordo/hub/` | Linked per profile |
| Plugin cache (marketplaces, cache) | Human config | `~/.hordo/store/plugins/` | Shared via symlinks |
| Runtime data (tasks, todos, history) | Runtime | `~/.hordo/profiles/shared/` | Always shared ([decision](/decisions/data-sharing-always-shared.md)) |
| Plugin state (`installed_plugins.json`) | Runtime | Profile `plugins/` | Isolated |
| Claude login state (`.claude.json`) of an account | Runtime | `~/.hordo/accounts/<name>/` | Per account ([decision](/decisions/accounts-as-activation-option.md)) |

Related: [profile manifest](/reference/profile-manifest.md), [hooks format](/reference/hooks-format.md),
[activation](/architecture/activation.md).
