# hordo - Harness Ordo

**Current version: v0.73.0**

Go CLI tool (`github.com/samhvw8/harness-ordo`) for managing profiles, cross-harness Hook IR, and multi-account isolation across unmodified AI coding harnesses (`claude`, `agy`, `codex`, `opencode`, `omp`, `pi`) via a central hub (`~/.hordo/`). Uses Cobra for CLI, go-toml/v2 for TOML config, gopkg.in/yaml.v3 for YAML, and Bubble Tea for interactive TUI selection.

## Knowledge

Project knowledge lives in the OKF bundle at [`.okf/`](.okf/index.md). Read `.okf/index.md` first and
follow links only into what the task needs. Load the `okf` skill before editing the bundle.

| Need | Go to |
|------|-------|
| What hordo is, concepts, spec, release history | `.okf/product/` |
| Package layout, `~/.hordo` tree, key types, activation | `.okf/architecture/` |
| File formats (`profile.toml`, `hordo.toml`, hooks, templates) | `.okf/reference/` |
| Bundles, project setup, sources, bootstrap, harness integrations | `.okf/features/` |
| Commands and flags | `.okf/cli/` |
| Code standards, workflow, keeping knowledge current | `.okf/engineering/` |
| Why we chose X / what must not return | `.okf/decisions/`, `.okf/anti-patterns/` |

## Development Commands

```bash
go build -o hordo ./cmd/hordo # Build binary
go test ./...                 # Run all tests
go test ./... -v              # Verbose test output
go mod tidy                   # Update dependencies
./hordo --help                # Test CLI
```

`.claude/rules/` holds only the always-on constraints; everything else belongs in the bundle
(`.okf/engineering/knowledge-maintenance.md`).
