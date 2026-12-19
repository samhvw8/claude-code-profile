---
type: File Format
title: .hordo.yaml project config
description: Project-level file that names a profile for automatic selection with hordo auto (historical).
tags: [reference, config, activation]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: ccp-spec
    resource: "docs/ccp-spec.md (removed 2026-09-14 by the OKF migration)"
    title: ccp product specification
---

# Schema

```yaml
# .hordo.yaml (or legacy .ccp.yaml, project root)
profile: dev
```

`hordo auto` (legacy `ccp auto`, hidden) looked for `.ccp.yaml` or `.ccp.yml` in the current directory and its
parents, and printed the profile name, or its path with `--path`.

# Examples

```bash
# .bashrc / .zshrc
export CLAUDE_CONFIG_DIR=$(hordo auto --path 2>/dev/null || echo ~/.claude)
```

For the active env-file and shim approach (`mise.toml`, `.envrc`, `hordo use --harness`) see [activation](/architecture/activation.md).
