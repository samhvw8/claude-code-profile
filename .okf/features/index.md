# Features

* [Bundles](bundles.md) - Atomic, non-separable groups of hub items that are linked and removed as one unit.
* [Project setup](project-setup.md) - Copying hub items into a project's .claude/ directory so a team uses them without hordo, or linking source items into it for this machine only.
* [Source system](source-system.md) - Finding and installing hub items from skills.sh and GitHub, including the repository layouts hordo discovers.
* [Output styles](output-styles.md) - The output-styles hub item type: linked into Claude Code like commands, and carried into omp, pi, opencode, codex and agy as a generated file because they have no output styles.
* [Bootstrap (multi-machine sync)](bootstrap.md) - Setting hordo up on another machine — pull sources and fix profiles after dotfiles land; chezmoi users can also push local-only hub items.

# Integrations

* [omp (oh-my-pi)](omp/) - Mirroring a profile into omp's own agent directory: what is linked, global context, switching, health, teardown.
* [opencode](opencode.md) - Mirroring a profile into opencode: what opencode already reads, what hordo converts and writes, ownership, and when it follows automatically.
* [agy (Antigravity CLI)](agy.md) - Mirroring a profile into ~/.gemini/config: context link, GEMINI.md style, converted rules and agents, skill links, ownership, and following.
* [codex (OpenAI Codex CLI)](codex.md) - Mirroring a profile into CODEX_HOME: merged AGENTS.md, skills, prompts, TOML agents, hooks.json, isolated session MCP injection, and multi-account auth.
* pi - `hordo pi sync` merges context/rules into `AGENTS.md`, links skills/prompts, and carries the output style in `APPEND_SYSTEM.md`; see [output styles](output-styles.md).
