---
type: Filesystem Layout
title: The ~/.ccp directory layout
description: What lives under ~/.ccp — hub, store, sources, profiles, shared data — and how each class of data is shared.
tags: [architecture, filesystem, hub, profiles]
generated: { by: claude-code/claude-opus-5-5, at: 2026-11-28T01:00:00Z }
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
~/.ccp/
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
│       ├── settings-fragment.json   # Captured edits (ccp profile capture)
│       ├── mcp.json            # Optional shared MCP servers; ccp run passes --mcp-config=<it> (0600, not in git)
│       ├── skills/ agents/ hooks/ rules/ commands/  # Relative symlinks → hub
│       ├── plugins/
│       │   ├── marketplaces → store/plugins/marketplaces
│       │   ├── cache → store/plugins/cache
│       │   └── installed_plugins.json   # Per profile
│       └── tasks/ todos/ … → shared/
├── accounts/<name>/            # Account folder: a CLAUDE_CONFIG_DIR with its own login (--account)
│   ├── .ccp-account.toml       # profile = "<linked profile>", optional harness, pool, migrated_from, token_created
│   ├── .ccp-token              # Account token (0600), only where there is no Keychain (macOS: Keychain item ccp-account-token-<name>)
│   ├── .claude.json            # Own state and oauthAccount; seeded once, never overwritten
│   ├── .ccp-usage.json         # Last plan-usage read (and last failed try), for --account auto
│   ├── .ccp-last-used          # Touched when ccp starts the account (least-recently-used fallback)
│   ├── .ccp-relink.lock        # flock held while ccp run/env/session or 'account pool' links the account (released once the process starts)
│   └── <entry> → profiles/<profile>/<entry>   # Absolute symlinks to every other profile entry
├── harnesses/                  # Custom harness plugins (<id>.toml manifests or <id> executables)
├── state/
│   ├── harnesses/<id>.json     # Copy/link ownership ledger and opt-in marker per custom harness
│   ├── project-links.toml      # Project roots with ccp project install --link links; machine-local
│   ├── settings/<profile>.json  # What ccp last wrote to each settings.json; machine-local
│   ├── agy-hooks/<conversation>.ctx    # Context a tool hook left for agy's next model call (ccp hook-adapt); deleted when handed over
│   ├── agy-settings/<account>.json     # Session settings for an agy account run (main agy settings + the account's list items), passed with --settings
│   ├── token-runs/<account>/<profile>/  # Token-run folder: CLAUDE_CONFIG_DIR of an account run with its token on another profile (own .claude.json, links to the profile; no binding, no secret)
│   └── usage/<key>.json         # Cached usage of unmanaged logins (0600, 5m window); machine-local
└── ccp.toml                    # Config + installed sources

~/.claude → .ccp/profiles/<active>   # Global activation symlink (relative)
```

Symlinks are relative so a profile tree survives being synced to another machine.

# Data classification

| Type | Category | Location | Sharing |
|------|----------|----------|---------|
| Hub items (skills, agents, hooks, rules, commands, output styles) | Human config | `~/.ccp/hub/` | Linked per profile |
| Plugin cache (marketplaces, cache) | Human config | `~/.ccp/store/plugins/` | Shared via symlinks |
| Runtime data (tasks, todos, history) | Runtime | `~/.ccp/profiles/shared/` | Always shared ([decision](/decisions/data-sharing-always-shared.md)) |
| Plugin state (`installed_plugins.json`) | Runtime | Profile `plugins/` | Isolated |
| Claude login state (`.claude.json`) of an account | Runtime | `~/.ccp/accounts/<name>/` | Per account ([decision](/decisions/accounts-as-activation-option.md)) |

Related: [profile manifest](/reference/profile-manifest.md), [hooks format](/reference/hooks-format.md),
[activation](/architecture/activation.md).
