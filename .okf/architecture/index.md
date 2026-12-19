# Architecture

* [Package layout](package-layout.md) - How hordo's Go code is split between a thin Cobra command layer and domain packages under internal/.
* [The ~/.hordo directory layout](directory-layout.md) - What lives under ~/.hordo — hub, store, sources, profiles, shared data — and how each class of data is shared.
* [Key types and functions](key-types.md) - The Go types and entry points most changes touch — Paths, Manifest, Source, HordoConfig, Template, and settings generation.
* [Profile activation](activation.md) - How a profile becomes active — per project through env files, globally through the ~/.claude symlink, or per command.
