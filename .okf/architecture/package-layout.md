---
type: Architecture
title: Package layout
description: How ccp's Go code is split between a thin Cobra command layer and domain packages under internal/.
tags: [architecture, go, packages]
generated: { by: claude-code/claude-opus-5-5, at: 2026-10-01T00:00:00Z }
sources:
  - id: dev-reference
    resource: "docs/dev-reference.md (removed 2026-09-14 by the OKF migration)"
    title: Developer reference
  - id: claude-md
    resource: "CLAUDE.md (pre-migration version, 2026-09-14)"
    title: Project CLAUDE.md
---

# Layout

Module path: `github.com/samhvw8/claude-code-profile`. The binary's `main` package lives in
`cmd/ccp/`, so it builds with `go build -o ccp ./cmd/ccp` and installs with
`go install github.com/samhvw8/claude-code-profile/cmd/ccp@latest`.

```
internal/
├── accountusage/ # OAuth usage/profile polling & least-used selection (--account auto)
├── config/       # Path resolution, types, CcpConfig (ccp.toml), CcpLock (ccp.lock), hook JSON types
├── harness/      # Composable data-driven Harness registry (6 CLIs + optional AccountDriver)
├── hookadapt/    # Runs Claude Code hooks under another harness's hook events (agy payload and answer translation)
├── hub/          # Hub scanning, item management, settings templates, bundles, item-name validation
├── migration/    # Init, reset, hook/credential helpers
├── plan/         # Pure profile/harness/style/account precedence resolver
├── profile/      # Profile CRUD, manifest, settings generation, sync, drift, and harness renderers
│   ├── codex.go          # Global CODEX_HOME sync, TOML agent conversion, merged AGENTS.md + style
│   ├── codex_accounts.go # Codex account metadata and codex-home/auth.json isolation
│   ├── pi.go             # Self-contained pi agent sync/reset/managed links & copies
│   └── render_codex.go   # Content-addressed immutable CODEX_HOME renders & mcp_servers injection
├── source/       # Unified source system (providers, registries, installer, shadow links)
├── store/        # Shared atomic file/symlink writers (WriteAtomic) and sibling flock primitives
├── symlink/      # Platform-specific symlink operations (unix/windows build tags)
└── tree/         # Immutable File/Symlink Tree, O(1) Materialize snapshots, and write-ahead OwnedSyncer

cmd/              # Cobra commands consolidated by command/feature area
└── ccp/          # main package — the binary entry point
```

# Rules of the layout

| Rule | Detail |
|------|--------|
| Thin `cmd/` | Parse flags, call domain logic, print. No domain logic in commands |
| Feature-grouped `cmd/` | Consolidated by command/domain (`cmd/<command>.go`, helpers split only when large) |
| Interfaces for testability | `Scanner`, `Manager`, `Detector` — only where a test needs a seam |
| Platform code | Build tags, e.g. `//go:build !windows` in `internal/symlink` |

Related: [key types](/architecture/key-types.md), [code standards](/engineering/code-standards.md).
