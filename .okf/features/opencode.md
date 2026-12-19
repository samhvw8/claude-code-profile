---
type: Feature
title: "opencode integration"
description: "Mirroring a profile into opencode: what opencode already reads, what hordo converts and writes, ownership, and when it follows automatically."
resource: internal/profile/opencode.go
tags: [feature, integration, opencode]
generated: { by: google-antigravity/claude-opus-4-6, at: 2026-12-19T08:00:00Z }
sources:
  - id: opencode-rules-docs
    resource: https://github.com/anomalyco/opencode/blob/dev/packages/web/src/content/docs/rules.mdx
    title: opencode rules and Claude Code compatibility
  - id: opencode-agent-docs
    resource: https://github.com/anomalyco/opencode/blob/dev/packages/core/src/plugin/skill/customize-opencode.md
    title: opencode agent file format
---

# What reaches opencode, and how

| Profile part | How opencode gets it |
|--------------|----------------------|
| `CLAUDE.md`, skills | opencode reads `~/.claude/CLAUDE.md` and `~/.claude/skills/` itself, so they follow the active profile with no hordo work[^opencode-rules-docs] |
| Rules | The user points opencode's `instructions` at `"{env:HOME}/.claude/rules/*.md"` once; the glob follows the profile |
| Agents, commands | `hordo opencode sync` writes converted copies into `~/.config/opencode/agent/` and `command/` |
| Output style | `hordo opencode sync` writes the active style's body into `~/.config/opencode/output-style.md`; the user adds that path to `instructions` once, and sync prints the entry while `opencode.json` does not name the file ([output styles](/features/output-styles.md)) |
| Hooks | Not mirrored: opencode runs hooks as TypeScript plugins, which hordo cannot generate; sync names the profile's hooks so the gap is visible |

The directory is `$XDG_CONFIG_HOME/opencode` when set, else `~/.config/opencode` — the same rule
opencode uses for its config path.

# Conversion

Copies, not links, because the frontmatter differs.[^opencode-agent-docs] opencode passes unknown
frontmatter fields to the model provider as options, so hordo writes only fields opencode understands:

| Claude Code field | opencode output |
|-------------------|-----------------|
| `description` | kept; an agent without one is skipped and reported |
| — | `mode: subagent` added |
| `model` | kept only when already a `provider/model` ID; `inherit`, `opus`, `sonnet` are dropped so the agent uses opencode's configured model |
| `tools: Read, Write, …` | an allowlist becomes a `tools:` map — listed tools `true`, the other built-ins `false` |
| `color` | kept only as `#rrggbb` |
| `name`, others | dropped (the filename is the name) |

Commands keep `description` and a `provider/model` `model`; `allowed-tools` and `argument-hint`
have no opencode equivalent. Bodies are unchanged — both harnesses use `$ARGUMENTS`.

The style file is not converted: it is the body of the style the profile's `outputStyle` selects,
and it is removed when the profile selects none. Unlike agents and commands, it is owned through
the shared carrier ledger of [output styles](/features/output-styles.md), not `opencode.json`'s
state, so `hordo reset` can remove it. hordo never edits
`opencode.json`; the `instructions` check is a plain text search that only decides whether to print
the hint, and only for a style file hordo owns — a user's own `output-style.md`, or hordo's edited by
hand, gets no hint. When the style lookup is unknown (unreadable `settings.json`), hordo's file is
kept, neither rewritten nor removed.

# Ownership

hordo records each file it writes, with its hash, in `~/.hordo/state/opencode.json`, and only ever
replaces or removes those:

* a file hordo did not write where a copy would go is left alone and reported as occupied;
* a hordo file edited by hand since is left alone and reported, and stops being hordo's once the item
  leaves the profile;
* a file identical to what hordo would write is adopted.

# Following the profile

The first `hordo opencode sync` opts in (the state file exists). After that hordo re-syncs, quietly
unless something changed, on `hordo use -g`, on link/unlink, interactive link, `profile edit` and
`profile sync` of the active profile, and on `hordo bootstrap`. `hordo opencode` is hidden
([command surface](/decisions/command-surface.md)).

[^opencode-rules-docs]: opencode rules docs — Claude Code compatibility section.
[^opencode-agent-docs]: opencode agent docs — allowed frontmatter fields; unknown fields route into `options`.
