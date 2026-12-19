---
type: Concept Model
title: Core concepts and glossary
description: The user-facing concepts hordo is allowed to have (at most seven, six in use), bundles as a composite hub item, and the glossary.
tags: [product, concepts, glossary]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: identity-rule
    resource: ".claude/rules/01-project-identity.md (pre-migration version, 2026-09-14)"
    title: Project identity rule
  - id: ccp-spec
    resource: "docs/ccp-spec.md (removed 2026-09-14 by the OKF migration)"
    title: ccp product specification
---

# The concepts

hordo has a hard budget of seven user-facing concepts; adding an eighth requires removing
one ([design principles](/engineering/design-principles.md)).[^identity-rule] The budget was five
until 2026-11-18, when it rose to seven "for now" and Account became the sixth
([decision](/decisions/account-concept.md)).

| Concept | What |
|---------|------|
| **Hub** | Central directory of reusable components: skills, agents, hooks, rules, commands, output styles |
| **Profile** | Named configuration that references hub items plus an optional settings template |
| **Settings Template** | Complete `settings.json` stored in the hub, referenced by name ([details](/reference/settings-templates.md)) |
| **Source** | External repository providing hub items — GitHub, skills.sh ([details](/features/source-system.md)) |
| **Activation** | How a profile becomes active — `hordo use -g` globally, an env var per project, optionally under an account (`--account`) ([details](/architecture/activation.md)) |
| **Account** | A login a profile runs under: a folder in `~/.hordo/accounts/<name>/` that keeps its own `claude`, `agy`, or `codex` login; `hordo account` lists and adds them ([decision](/decisions/account-concept.md)) |

# Bundles are a kind of hub item, not a concept

A **bundle** is an atomic group of hub items (skill + agent + hook + …) installed, linked,
and removed together. Members live inside `hub/bundles/<name>/` and are never exposed as
standalone leaf items, so "cannot install separately" is structural rather than a guard.
Bundles are deliberately excluded from `config.AllHubItemTypes()`. See
[bundles](/features/bundles.md) and [the bundles decision](/decisions/bundles-atomic-composite.md).

# Glossary

| Term | Definition |
|------|------------|
| **Hub** | Central repository of reusable Claude Code components |
| **Profile** | Complete Claude Code configuration directory that can be activated |
| **Manifest** | `profile.toml`, which declares what a profile contains ([schema](/reference/profile-manifest.md)) |
| **Drift** | A profile directory that no longer matches its manifest |
| **Settings Template** | Complete `settings.json` in the hub, referenced by name |
| **Hook Type** | Event that triggers a hook — `SessionStart`, `PreToolUse`, … ([format](/reference/hooks-format.md)) |
| **Project Config** | `.hordo.yaml` (legacy `.ccp.yaml`) in a project root for automatic profile selection ([format](/reference/project-config.md)) |
| **Source** | External repository (GitHub, skills.sh) that provides hub items |
| **Account** | A folder under `~/.hordo/accounts/` that runs a profile under its own harness login; chosen at Activation with `--account` ([concept decision](/decisions/account-concept.md), [mechanism](/decisions/accounts-as-activation-option.md)) |

[^identity-rule]: Project identity rule
