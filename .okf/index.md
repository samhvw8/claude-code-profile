---
okf_version: "0.3"
---

# hordo — Harness Ordo

Go CLI that manages profiles, cross-harness Hook IR, and multi-account isolation across unmodified AI coding harnesses (`claude`, `agy`, `codex`, `opencode`, `omp`, `pi`) through a central hub of skills, agents, hooks, rules, commands, and output styles. Start with the product overview, then follow the section that matches the task.

# Start here

* [Product overview](product/overview.md) - The problem hordo solves, its solution, explicit non-goals, assumptions, and deferred questions.
* [Core concepts and glossary](product/core-concepts.md) - The user-facing concepts hordo is allowed to have (at most seven, six in use), bundles as a composite hub item, and the glossary.
* [Design principles](engineering/design-principles.md) - How design choices are made in hordo — reuse over abstraction, a seven-concept budget, flags over commands, one-function settings generation.
* [Development and release workflow](engineering/workflow.md) - How to change hordo safely — build and test loop, common tasks, release and tagging, git rules, version tracking.

# Sections

* [Product](product/) - Spec: problem, concepts, user stories, journeys, acceptance criteria, release history.
* [Architecture](architecture/) - Package layout, the ~/.hordo tree, key Go types, profile activation.
* [Reference](reference/) - File formats: profile.toml, hordo.toml, .hordo.yaml, hooks, settings templates.
* [Features](features/) - Bundles, project setup, source system, bootstrap, and harness integrations (agy, codex, omp, opencode, pi).
* [CLI](cli/) - Command reference and flags.
* [Engineering](engineering/) - Code standards, design principles, workflow, knowledge maintenance.
* [Decisions](decisions/) - Settled choices with rationale; not re-opened without a user request.
* [Anti-patterns](anti-patterns/) - Approaches that were tried, removed, and must not return.
