---
type: Feature
title: Project setup
description: Copying hub items into a project's .claude/ directory so a team uses them without hordo, or linking source items into it for this machine only.
tags: [feature, project]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: dev-reference
    resource: "docs/dev-reference.md (removed 2026-09-14 by the OKF migration)"
    title: Developer reference
---

# Overview

hordo is the authoring tool; `.claude/` is the distribution format. One person runs
`hordo project add`, commits `.claude/`, and the team uses Claude Code without hordo. Items are
**copied**, not symlinked, so the project is self-contained and git-committable.

# Examples

```bash
hordo project add skills/coding agents/reviewer   # copy from the hub
hordo project add -i                              # interactive picker
hordo project install owner/repo skills/my-skill  # install from a source directly
hordo project install owner/repo --all
hordo project install owner/repo -i
hordo project install owner/repo skills/x --link  # link, recorded in <project>/hordo.toml
hordo project install                             # recreate the links of <project>/hordo.toml
hordo project update [source]                     # update the project's sources and hordo.lock
hordo project list                                # items in the project's .claude/
hordo project remove skills/coding
```

# Behavior

| Aspect | Behavior |
|--------|----------|
| Project root | Nearest `.git/` walking up from cwd; override with `--dir` |
| Valid types | skills, agents, hooks, rules, commands, output-styles |
| `project add` | Copies from the local hub |
| `project install` | Fetches from GitHub/skills.sh straight into the project; not tracked in the registry; overwrites existing items |
| `project install --link` | Absolute links into `~/.hordo/sources/`; source in the project's own `hordo.toml` + `hordo.lock` (read-only fallback to legacy `ccp.toml`/`ccp.lock`); both files and the links go into `.git/info/exclude`; never replaces a real file ([decision](/decisions/project-linked-sources.md)) |
| `project list` | Marks linked items with their source, or as a broken link |
| `project remove` | Removes a link without touching the clone, and drops it from the project `hordo.toml` |
| Other harnesses | omp loads project `.claude/` by default, and Codex reads project `.agents/skills/`, so project setup already covers them — see [omp overview](/features/omp/overview.md) |
