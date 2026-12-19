# omp (oh-my-pi) integration

* [omp integration overview](overview.md) - Why hordo mirrors a profile into omp's own agent directory, what the mirror covers, and the hordo omp commands.
* [What hordo links into omp](linking.md) - The item types hordo links, why rules and hooks are not linked, the reporter-only loadability check, link identity, and what is never overwritten.
* [omp global context (AGENTS.md, RULES.md, APPEND_SYSTEM.md)](global-context.md) - The user-level files hordo sets up so omp sessions get the profile's CLAUDE.md, every rule, and its output style.
* [Following profile switches in omp](profile-switching.md) - How hordo use -g and hordo bootstrap keep omp in step with the active profile, and what counts as opting in.
* [omp health checks and live verification](health-and-verification.md) - What hordo omp list and hordo doctor report about omp, and how doctor --verify-omp asks a live omp what it loaded.
* [omp teardown and path resolution](teardown-and-paths.md) - How hordo finds every omp agent directory it may have written into, removes exactly its own paths, and resolves omp named profiles.
