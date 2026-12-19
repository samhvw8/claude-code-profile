---
type: Principle
title: Design principles
description: How design choices are made in hordo — reuse over abstraction, a seven-concept budget, flags over commands, one-function settings generation.
tags: [engineering, design, principles]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: principles-rule
    resource: ".claude/rules/02-design-principles.md (pre-migration version, 2026-09-14)"
    title: Design principles rule
---

# Simplicity over abstraction

Reuse existing types and patterns before creating new ones. When the choice is "new type or
reuse", reuse wins by default; propose a new abstraction only when reuse is genuinely impossible.

> "Combine and reduce complex for easy to extend and maintain"

# Complexity budget

| Rule | Consequence |
|------|-------------|
| Max 7 user-facing concepts, 6 in use ([the concepts](/product/core-concepts.md)); 5 until 2026-11-18 ([decision](/decisions/account-concept.md)) | An eighth requires removing one |
| No processor/builder interfaces for single-path logic | Plain functions ([anti-pattern](/anti-patterns/processor-interface-chains.md)) |
| A feature that can be a flag on an existing command is a flag | No new command |
| Power-user commands may be hidden (`Hidden: true`) | Keeps the visible surface near 18 commands ([decision](/decisions/command-surface.md)) |

# Settings generation is one function

```go
func GenerateSettings(manifest *Manifest, paths *config.Paths, profileDir string) (map[string]interface{}, error)
```

Load the template → overlay hooks → return the settings map. No interfaces
([key types](/architecture/key-types.md)).

# Data is always shared

All data directories (tasks, todos, history, …) are symlinked to `~/.hordo/profiles/shared/`, with
no per-type configuration ([decision](/decisions/data-sharing-always-shared.md)).

# What must not return

The [anti-patterns](/anti-patterns/) list what was tried and removed. Settled
[decisions](/decisions/) are not re-opened without a user request.
