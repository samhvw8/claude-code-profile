---
type: Decision
title: "Custom harness plugins use declarative TOML manifests or JSON stdin/stdout executables"
description: "2026-11-22: Extend ccp to new harnesses without an embedded JS VM via ~/.ccp/harnesses/<id>.toml or executable plugins (~/.ccp/harnesses/<id> or ccp-harness-<id> on PATH) returning a validated HarnessPlan."
tags: [decision, harness, plugins, architecture]
decided: 2026-11-22
generated: { by: antigravity/gemini-4-neon, at: 2026-11-22T00:46:00Z }
---

# Decision (Updated 2026-12-17 — Removed in favor of `internal/harness` + self-contained `pi`)

The custom TOML/executable plugin SDK (`~/.ccp/harnesses/<id>.toml`, `ccp harness list/sync/check/remove`) was removed on branch `thanos-lego-bricks`. All 6 supported CLIs (`claude`, `agy`, `codex`, `opencode`, `omp`, `pi`) are composed as data records in `internal/harness` backed by shared `internal/store`, `internal/plan`, and `internal/tree` primitives, with `pi` implemented directly in `internal/profile/pi.go` (`~/.ccp/state/harnesses/pi.json`).

Originally (2026-11-22), custom harnesses extended `ccp` through a hidden `ccp harness` command (`list`, `sync`, `check`,
`remove`) backed by two non-JS plugin formats that both produce one shared `HarnessPlan`:

1. **Declarative TOML manifests** (`~/.ccp/harnesses/<id>.toml`, plus embedded built-in manifests
   such as `harnesses/pi.toml`) for standard path/copy/link/merge harnesses (`~` and trimmed
   `${env:NAME:-default}` expansion, `[context]`, `[skills]` (`link` only),
   `[commands]` (`link`|`copy`), `[agents]` (`link`|`copy`), `[rules]` (`link`|`copy`|`merge`), and
   `[output_style]`). Unknown TOML fields, unset `${env:NAME}` without a default, cross-section path
   collisions (identical or nested targets), and relative roots are rejected.
2. **Executable stdin/stdout JSON plugins** (`~/.ccp/harnesses/<id>` or `ccp-harness-<id>` on
   absolute `PATH` directories) for harnesses needing custom frontmatter or format transforms.
   `ccp` pipes a read-only `HarnessInput` (`api_version: 1`) on `stdin` and reads a strict
   `HarnessPlan` (`api_version: 1`, unknown fields rejected) on `stdout` under a 10-second timeout
   (`WaitDelay` 2s) and 16 MiB stdout cap.

Built-in harness IDs (`claude`, `omp`, `opencode`, `pi`, `agy`) are reserved: custom files in
`~/.ccp/harnesses/` or on `PATH` using a reserved ID are flagged as invalid by `harness list`,
`harness check`, and `doctor` instead of shadowing embedded manifests.

# Safety and ownership

Plugins never touch disk. `ccp` validates every returned path and executes the plan itself:

- `root` must be absolute and cannot be `/`, `$HOME`, inside `~/.ccp`, or inside `~/.claude`.
- Every relative path in `links`, `copies`, and `style_file` must stay inside `root` (no `..`, no
  absolute paths, no `\`) with no duplicate normalized keys or ancestor/descendant overlaps.
- Source read failures or broken symlinks when merging context/rules or copying items keep existing
  copies intact via internal `keepCopies` rather than deleting or truncating them.
- Every link target must resolve strictly inside `~/.ccp` after `EvalSymlinks`.
- Every intermediate parent directory under `root` is checked with `os.Lstat`; symlinked or
  non-directory parents are refused for links, copies, `style_file`, and `harness remove`.
- Copies reuse `syncCopies` with a per-harness hash ledger at `~/.ccp/state/harnesses/<id>.json`
  (also the opt-in marker for `followHarnesses`). Changing `root` retires old copies and links from
  the previous root; removing or changing `style_file` retires the previous carrier under group
  `harness:<id>:`.
- `ccp reset` removes ccp-owned links (`HarnessManagedLinks`) and unedited ccp-generated copies
  (`HarnessManagedCopies`, hash-checked before deletion so hand edits stay intact) across built-in
  `pi` and opted-in custom harnesses. `ccp doctor` checks opted-in built-ins and all non-built-in
  plugins (skipping un-opted-in built-in env errors while still reporting shadowing plugins).

# Alternatives rejected

- **Embedded QuickJS or pure-Go JS VM (`sobek`/`goja`):** QuickJS breaks `CGO_ENABLED=0` static
  builds; even a pure-Go JS VM adds permanent Host API and two-language maintenance cost that is
  unjustified while `ccp` can delegate complex transforms to external executables over JSON.
- **TOML-only DSL:** Pushing frontmatter transforms or custom logic into TOML turns config into an
  ad-hoc programming language.
