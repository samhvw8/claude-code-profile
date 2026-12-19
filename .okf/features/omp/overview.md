---
type: Integration
title: omp integration overview
description: Why hordo mirrors a profile into omp's own agent directory, what the mirror covers, and the hordo omp commands.
resource: internal/profile/omp.go
tags: [omp, integration, harness]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: dev-reference
    resource: "docs/dev-reference.md, section omp (oh-my-pi) Portability (removed 2026-09-14 by the OKF migration)"
    title: Developer reference
    last_modified: 2026-09-14
---

# Why a mirror exists

omp (oh-my-pi) reads its own user config from `~/.omp/agent/` (skills, agents, rules, commands,
hooks, tools, settings). It loads *foreign* user-level config — including `~/.claude` — only
when its `enabledProviders` setting opts in, and that defaults to empty. A hordo profile at
`~/.claude` is therefore invisible to omp. hordo links hub items into omp's own directories,
which omp always loads.

# What the mirror covers

| Profile content | In omp | Concept |
|-----------------|--------|---------|
| skills, agents, commands | Linked into `~/.omp/agent/<type>/` | [linking](/features/omp/linking.md) |
| rules | Carried in a generated `RULES.md`, never linked | [global context](/features/omp/global-context.md) |
| `CLAUDE.md` | `AGENTS.md` symlink | [global context](/features/omp/global-context.md) |
| hooks, settings templates | Not mirrored — different mechanism and schema | [linking](/features/omp/linking.md) |

Project scope needs no mirror: omp's `enabledProviders` gate covers only foreign *user-level*
roots, and project roots (`<project>/.claude/`, `<project>/.omp/`) load by default. A project
set up with [`hordo project add`](/features/project-setup.md) is already visible to omp there —
verified with a project-level `.claude/skills/` skill. `hordo omp` covers the user-level half.

# Commands

`hordo omp` is hidden (power-user tier). Full table: [CLI reference](/cli/command-reference.md).

```bash
hordo omp link skills/debugging commands/ship.md  # link hub items into omp
hordo omp link                                    # interactive picker
hordo omp sync                                    # mirror the active profile
hordo omp sync dev                                # mirror a named profile
hordo omp list                                    # links and diff vs the active profile
hordo omp unlink skills/debugging                 # remove hordo links
hordo omp unlink                                  # interactive picker
hordo omp unlink --all                            # remove everything hordo set up
hordo omp --profile work sync                     # target an omp named profile
hordo doctor --verify-omp                         # ask a live omp what its prompt carries
```

See also: [profile switching](/features/omp/profile-switching.md),
[health and verification](/features/omp/health-and-verification.md),
[teardown and path resolution](/features/omp/teardown-and-paths.md), and the decision trail in
[decisions](/decisions/).
