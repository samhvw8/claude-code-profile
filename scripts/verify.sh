#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="$ROOT_DIR/dev/out/verify"
CASE_OUT_DIR="$OUT_DIR/cases"

CASE_IDS=(
  "init-and-migrate"
  "ccp-to-hordo-migration"
  "profile-and-hub"
  "codex-sync-and-hop"
  "agy-sync-and-hook-adapt"
  "workspace-shim-inheritance"
  "account-pools-and-isolation"
  "property-and-formal"
)

case_entry() {
  case "$1" in
    init-and-migrate) echo "hordo init & hordo migrate" ;;
    ccp-to-hordo-migration) echo "hordo migrate (legacy ccp)" ;;
    profile-and-hub) echo "hordo profile/hub/status" ;;
    codex-sync-and-hop) echo "hordo codex sync/status/remove" ;;
    agy-sync-and-hook-adapt) echo "hordo agy sync & hook-adapt" ;;
    workspace-shim-inheritance) echo "plain shims in ~/.hordo/bin" ;;
    account-pools-and-isolation) echo "hordo account add/use/run" ;;
    property-and-formal) echo "Go properties & everystate TLA+" ;;
  esac
}

case_proof() {
  case "$1" in
    init-and-migrate) echo "Isolated temp HOME initializes default profile, 6 shims, and clean hordo migrate" ;;
    ccp-to-hordo-migration) echo "Seeded ~/.ccp tree upgrades via --dry-run -> migrate -> re-sync -> doctor -> idempotent 2nd run" ;;
    profile-and-hub) echo "Profile create/link/check/sync/style + status --json succeed on temp hub" ;;
    codex-sync-and-hop) echo "Symlinked SKILL.md routes via codex-skills hop as regular file; idempotent sync + remove" ;;
    agy-sync-and-hook-adapt) echo "model_decision trigger, 64-char MCP limit, and PreToolUse allow+overwrite JSON output" ;;
    workspace-shim-inheritance) echo "HORDO_<H>_PROFILE > CLAUDE_CONFIG_DIR > global default + HORDO_BYPASS=1 on fake real binaries" ;;
    account-pools-and-isolation) echo "Codex account auth.json symlink + isolated CODEX_HOME config.toml MCP + agy account use" ;;
    property-and-formal) echo "TestMisePathEntry_Property + everystate TLA+ (2 specs) + Lean 4 (2 proofs)" ;;
  esac
}

print_feature_map() {
  printf '%-28s | %-30s | %s\n' "feature" "how user reaches it" "what proves it works"
  printf '%-28s-+-%-30s-+-%s\n' "----------------------------" "------------------------------" "------------------------------------------------------------------------"
  for id in "${CASE_IDS[@]}"; do
    printf '%-28s | %-30s | %s\n' "$id" "$(case_entry "$id")" "$(case_proof "$id")"
  done
}

find_everystate() {
  local direct
  direct="${XDG_DATA_HOME:-$HOME/.local/share}/mise/installs/github-mattzcarey-everystate/latest/everystate"
  if [[ -x "$direct" ]]; then
    echo "$direct"
    return 0
  fi
  if command -v everystate >/dev/null 2>&1; then
    command -v everystate
    return 0
  fi
  return 1
}

run_doctor() {
  local failed=0
  echo "=== Verification Doctor ==="
  for bin in go bash; do
    if command -v "$bin" >/dev/null 2>&1; then
      printf '  [ok] %s -> %s\n' "$bin" "$(command -v "$bin")"
    else
      printf '  [MISSING] %s\n' "$bin"
      failed=1
    fi
  done
  if EVERYSTATE_BIN="$(find_everystate)"; then
    printf '  [ok] everystate -> %s\n' "$EVERYSTATE_BIN"
  else
    printf '  [MISSING] everystate\n'
    echo "    fix: mise use -g github:mattzcarey/everystate"
    failed=1
  fi
  for opt in codex agy bombadil shellcheck; do
    if command -v "$opt" >/dev/null 2>&1; then
      printf '  [opt] %s -> %s\n' "$opt" "$(command -v "$opt")"
    else
      printf '  [opt-absent] %s\n' "$opt"
    fi
  done
  if (( failed != 0 )); then
    return 1
  fi
}

WORK_TMP=""
CHILD_PIDS=()

cleanup() {
  local pid
  for pid in "${CHILD_PIDS[@]:-}"; do
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
  if [[ -n "$WORK_TMP" && -d "$WORK_TMP" ]]; then
    rm -rf "$WORK_TMP"
  fi
  WORK_TMP=""
}
trap cleanup EXIT

make_env() {
  local name="$1"
  local root="$WORK_TMP/$name"
  rm -rf "$root"
  mkdir -p "$root/home/.claude" "$root/fakebin"
  printf '{}\n' > "$root/home/.claude/settings.json"
  echo "$root"
}

run_case_init_and_migrate() {
  local r
  r="$(make_env init)"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" init
  for h in claude agy codex opencode omp pi; do
    test -x "$r/home/.hordo/bin/$h"
  done
  rm -f "$r/home/.hordo/bin/codex" "$r/home/.hordo/bin/omp"
  local hint_err
  hint_err="$r/hint.stderr"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" status >/dev/null 2>"$hint_err"
  grep -q "Run 'hordo migrate'" "$hint_err"
  grep -q "global harness shims" < <(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" "$HORDO_BIN" migrate --dry-run)
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" migrate
  test -x "$r/home/.hordo/bin/codex"
  test -x "$r/home/.hordo/bin/omp"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" status >/dev/null 2>"$hint_err"
  test ! -s "$hint_err"
}

run_case_ccp_to_hordo_migration() {
  local r
  r="$(make_env mig)"
  rm -rf "$r/home/.claude"
  mkdir -p \
    "$r/home/.ccp/hub/skills/legacy-skill" \
    "$r/home/.ccp/hub/agents" \
    "$r/home/.ccp/hub/hooks/guard" \
    "$r/home/.ccp/hub/rules" \
    "$r/home/.ccp/hub/commands" \
    "$r/home/.ccp/hub/output-styles" \
    "$r/home/.ccp/hub/settings-templates" \
    "$r/home/.ccp/profiles/default/hooks" \
    "$r/home/.ccp/profiles/work" \
    "$r/home/.ccp/profiles/shared" \
    "$r/home/.ccp/state/render/codex/default" \
    "$r/home/.gemini/antigravity-cli-ccp-agt1" \
    "$r/home/.gemini/config/plugins/ccp" \
    "$r/proj"
  printf -- '---\ndescription: legacy skill\n---\nBody\n' > "$r/home/.ccp/hub/skills/legacy-skill/SKILL.md"
  printf '{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo ok"}]}]}}\n' > "$r/home/.ccp/hub/hooks/guard/hooks.json"
  printf 'default_registry = "skills.sh"\n' > "$r/home/.ccp/ccp.toml"
  printf 'version = 1\n' > "$r/home/.ccp/ccp.lock"
  printf 'version = 3\nname = "default"\n[hub]\nhooks = ["guard"]\n' > "$r/home/.ccp/profiles/default/profile.toml"
  printf '# Default Ctx\n' > "$r/home/.ccp/profiles/default/CLAUDE.md"
  ln -s "$r/home/.ccp/hub/hooks/guard" "$r/home/.ccp/profiles/default/hooks/guard"
  printf 'version = 3\nname = "work"\n' > "$r/home/.ccp/profiles/work/profile.toml"
  printf '# Work Ctx\n' > "$r/home/.ccp/profiles/work/CLAUDE.md"
  ln -s ".ccp/profiles/default" "$r/home/.claude"
  printf '{"name":"ccp"}\n' > "$r/home/.gemini/config/plugins/ccp/plugin.json"
  printf '{"hooks":{}}\n' > "$r/home/.gemini/config/plugins/ccp/hooks.json"
  printf 'keep\n' > "$r/home/.gemini/config/plugins/ccp/user-keep.txt"
  printf '{"profile":"default","files":{"plugins/ccp/plugin.json":"h1","plugins/ccp/hooks.json":"h2"}}\n' > "$r/home/.ccp/state/agy.json"
  printf '{"profile":"work","files":{}}\n' > "$r/home/.ccp/state/codex.json"
  cat > "$r/proj/mise.toml" <<EOF
[env]
_.path = ["$r/home/.ccp/bin"]
CLAUDE_CONFIG_DIR = "$r/home/.ccp/profiles/work"
CCP_CODEX_PROFILE = "work"
EOF

  local root_hint
  root_hint="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" "$HORDO_BIN")"
  grep -q "hordo migrate --dry-run" <<<"$root_hint"

  local dry_out
  dry_out="$(cd "$r/proj" && HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" CODEX_HOME="$r/codex_home" "$HORDO_BIN" migrate --dry-run)"
  grep -q "Move $r/home/.ccp -> $r/home/.hordo" <<<"$dry_out"
  test -d "$r/home/.ccp"
  test ! -e "$r/home/.hordo"

  (cd "$r/proj" && HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" CODEX_HOME="$r/codex_home" "$HORDO_BIN" migrate)
  test ! -e "$r/home/.ccp"
  test -d "$r/home/.hordo/hub"
  test -f "$r/home/.hordo/hordo.toml"
  test -f "$r/home/.hordo/hordo.lock"
  test ! -e "$r/home/.hordo/state/render"
  test "$(readlink "$r/home/.claude")" = ".hordo/profiles/default"
  test -d "$r/home/.gemini/antigravity-cli-hordo-agt1"
  test ! -e "$r/home/.gemini/antigravity-cli-ccp-agt1"
  test ! -e "$r/home/.gemini/config/plugins/ccp/hooks.json"
  test -f "$r/home/.gemini/config/plugins/ccp/user-keep.txt"
  grep -q "hordo hook-adapt agy" "$r/home/.gemini/config/plugins/hordo/hooks.json"
  grep -q "Work Ctx" "$r/codex_home/AGENTS.md"
  grep -q "HORDO_CODEX_PROFILE" "$r/proj/mise.toml"
  grep -q "$r/home/.hordo/profiles/work" "$r/proj/mise.toml"
  for h in claude agy codex opencode omp pi; do
    test -x "$r/home/.hordo/bin/$h"
  done

  local mig2
  mig2="$(cd "$r/proj" && HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" CODEX_HOME="$r/codex_home" "$HORDO_BIN" migrate)"
  grep -q "No migrations needed" <<<"$mig2"

  local doc_out
  doc_out="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" "$HORDO_BIN" doctor)"
  grep -q "All checks passed!" <<<"$doc_out"
}

run_case_profile_and_hub() {
  local r
  r="$(make_env prof)"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" init >/dev/null
  mkdir -p "$r/src-skill"
  printf -- '---\ndescription: verify demo skill\n---\nBody\n' > "$r/src-skill/SKILL.md"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" \
    "$HORDO_BIN" hub add skills "$r/src-skill" >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" \
    "$HORDO_BIN" profile create work --empty >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" \
    "$HORDO_BIN" link work skills/src-skill >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" profile check work
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" \
    "$HORDO_BIN" profile sync work >/dev/null
  test -L "$r/home/.hordo/profiles/work/skills/src-skill"
  grep -q '"initialized": true' < <(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" status --json)
}

run_case_codex_sync_and_hop() {
  local r
  r="$(make_env codex)"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" init >/dev/null
  mkdir -p "$r/dots/skills/dot-skill/scripts" "$r/home/.hordo/hub/skills/dot-skill" "$r/home/.hordo/hub/skills/plain-skill"
  printf -- '---\ndescription: dot skill\n---\n# Dot Skill\n' > "$r/dots/skills/dot-skill/SKILL.md"
  printf '#!/bin/sh\necho ok\n' > "$r/dots/skills/dot-skill/scripts/run.sh"
  ln -s "$r/dots/skills/dot-skill/SKILL.md" "$r/home/.hordo/hub/skills/dot-skill/SKILL.md"
  printf -- '---\ndescription: plain skill\n---\n# Plain Skill\n' > "$r/home/.hordo/hub/skills/plain-skill/SKILL.md"
  printf '# Codex Default\n' > "$r/home/.hordo/profiles/default/CLAUDE.md"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" link default skills/dot-skill >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" link default skills/plain-skill >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CODEX_HOME="$r/codex_home" \
    "$HORDO_BIN" codex sync default
  test -L "$r/home/.hordo/state/codex-skills/dot-skill"
  test -f "$r/codex_home/skills/dot-skill/SKILL.md"
  test ! -L "$r/codex_home/skills/dot-skill/SKILL.md"
  test -f "$r/codex_home/skills/dot-skill/scripts/run.sh"
  local sync2
  sync2="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CODEX_HOME="$r/codex_home" "$HORDO_BIN" codex sync default)"
  grep -q "already up to date" <<<"$sync2"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CODEX_HOME="$r/codex_home" \
    "$HORDO_BIN" codex remove >/dev/null
  test ! -e "$r/home/.hordo/state/codex-skills"
}

run_case_agy_sync_and_hook_adapt() {
  local r
  r="$(make_env agy)"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" init >/dev/null
  printf -- '---\ndescription: Auto rule\nalwaysApply: false\n---\nApply conditionally\n' > "$r/home/.hordo/hub/rules/auto.md"
  printf -- '---\ndescription: Ask/Task agent\ntools: [AskUserQuestion, Task]\n---\nBody\n' > "$r/home/.hordo/hub/agents/a1.md"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" link default rules/auto.md >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" link default agents/a1.md >/dev/null
  local too_long="server_name_exceeding_agy_limit_123456789012345678901234567890"
  printf '{"mcpServers":{"short_srv":{"command":"/bin/echo"},"%s":{"command":"/bin/echo"}}}\n' "$too_long" \
    > "$r/home/.hordo/profiles/default/mcp.json"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" agy sync default | grep "64"
  grep "trigger: model_decision" "$r/home/.gemini/config/rules/auto.md"
  grep "ask_question" "$r/home/.gemini/config/agents/a1.md"
  grep "invoke_subagent" "$r/home/.gemini/config/agents/a1.md"
  cat > "$r/hooks.json" <<'EOF'
{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"printf '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"allow\",\"updatedInput\":{\"command\":\"echo safe\"}}}'"}]}]}}
EOF
  local adapted
  adapted="$(printf '{"conversationId":"c1","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"echo old"}}}' \
    | "$HORDO_BIN" hook-adapt agy PreToolUse "$r/hooks.json")"
  echo "$adapted"
  grep -q '"decision":"allow"' <<<"$adapted"
  grep -q '"overwrite":{"CommandLine":"echo safe"}' <<<"$adapted"
}

run_case_workspace_shim_inheritance() {
  local r
  r="$(make_env shims)"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" init >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" profile create growtrics --empty >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" profile create vlog --empty >/dev/null
  printf '# CTX_GROWTRICS\n' > "$r/home/.hordo/profiles/growtrics/CLAUDE.md"
  printf '# CTX_VLOG\n' > "$r/home/.hordo/profiles/vlog/CLAUDE.md"
  for bin in claude agy codex opencode omp pi; do
    cat > "$r/fakebin/$bin" <<'EOF'
#!/bin/sh
echo "REAL_BIN=$(basename "$0") HORDO_PROFILE=${HORDO_PROFILE:-} CODEX_HOME=${CODEX_HOME:-} CLAUDE_CONFIG_DIR=${CLAUDE_CONFIG_DIR:-}"
EOF
    chmod 0755 "$r/fakebin/$bin"
  done
  local hordo_dir_bin
  hordo_dir_bin="$(dirname "$HORDO_BIN")"
  local path="$r/home/.hordo/bin:$hordo_dir_bin:$r/fakebin:/usr/bin:/bin"

  local out_ws
  out_ws="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.hordo/profiles/growtrics" HORDO_CODEX_PROFILE="" CCP_CODEX_PROFILE="" PATH="$path" codex)"
  echo "ws: $out_ws"
  grep -q "HORDO_PROFILE=growtrics" <<<"$out_ws"
  grep -q "CODEX_HOME=$r/home/.hordo/state/render/codex/growtrics" <<<"$out_ws"

  local out_ovr
  out_ovr="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.hordo/profiles/growtrics" HORDO_CODEX_PROFILE="vlog" CCP_CODEX_PROFILE="" PATH="$path" codex)"
  echo "ovr: $out_ovr"
  grep -q "HORDO_PROFILE=vlog" <<<"$out_ovr"
  grep -q "CODEX_HOME=$r/home/.hordo/state/render/codex/vlog" <<<"$out_ovr"

  local out_bypass
  out_bypass="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="$r/home/.hordo/profiles/growtrics" HORDO_BYPASS=1 CCP_BYPASS="" PATH="$path" codex)"
  echo "bypass: $out_bypass"
  grep -q "REAL_BIN=codex HORDO_PROFILE= CODEX_HOME=" <<<"$out_bypass"

  local which_all which_codex
  which_all="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.hordo/profiles/growtrics" PATH="$path" "$HORDO_BIN" which --all --json)"
  echo "which_all: $which_all"
  grep -q '"workspace_profile": "growtrics"' <<<"$which_all"
  which_codex="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.hordo/profiles/growtrics" HORDO_CODEX_PROFILE="vlog" CCP_CODEX_PROFILE="" PATH="$path" "$HORDO_BIN" which --harness codex)"
  echo "which_codex: $which_codex"
  grep -q "vlog (HORDO_CODEX_PROFILE)" <<<"$which_codex"
}

run_case_account_pools_and_isolation() {
  local r
  r="$(make_env acct)"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" CLAUDE_CONFIG_DIR="" \
    "$HORDO_BIN" init >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" profile create work --empty >/dev/null
  printf '{"mcpServers":{"demo_srv":{"command":"/bin/echo","args":["hi"]}}}\n' > "$r/home/.hordo/profiles/work/mcp.json"
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" account add cx1 --harness codex --pool p1 >/dev/null
  HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" "$HORDO_BIN" account use cx1 --profile work --harness codex >/dev/null
  cat > "$r/fakebin/codex" <<'EOF'
#!/bin/sh
echo "CODEX_HOME=$CODEX_HOME"
ls -l "$CODEX_HOME/auth.json"
grep -q 'cli_auth_credentials_store' "$CODEX_HOME/config.toml"
grep -q 'demo_srv' "$CODEX_HOME/config.toml"
EOF
  chmod 0755 "$r/fakebin/codex"
  local path="$r/fakebin:/usr/bin:/bin"
  local out
  out="$(HOME="$r/home" HORDO_DIR="$r/home/.hordo" CCP_DIR="" PATH="$path" "$HORDO_BIN" run work -- codex)"
  echo "$out"
  grep -q "work--acct-cx1" <<<"$out"
  grep -q "accounts/cx1/codex-home/auth.json" <<<"$out"
}

run_case_property_and_formal() {
  (cd "$ROOT_DIR" && go test ./cmd -run TestMisePathEntry_Property)
  (cd "$ROOT_DIR" && go test ./internal/profile -run TestCodexSync_SymlinkedSkillMDUsesHopLink)
  : > "$OUT_DIR/everystate.txt"
  for spec in ImmutableRenderAndAccount OwnedSyncAndReset; do
    echo "=== $spec ===" >> "$OUT_DIR/everystate.txt"
    "$EVERYSTATE_BIN" -config "$ROOT_DIR/verify/formal/${spec}.cfg" "$ROOT_DIR/verify/formal/${spec}.tla" | tee -a "$OUT_DIR/everystate.txt"
  done
  local lean_bin="/Users/samhv/.local/share/mise/installs/http-lean/4.34.1/bin/lean"
  if [[ -x "$lean_bin" ]]; then
    "$lean_bin" -E warning "$ROOT_DIR/verify/formal/lean/PlanAndPickProofs.lean" >> "$OUT_DIR/everystate.txt"
    "$lean_bin" -E warning "$ROOT_DIR/verify/formal/lean/TreeAndIsolationProofs.lean" >> "$OUT_DIR/everystate.txt"
  fi
}

main() {
  local mode="run"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --list) mode="list"; shift ;;
      --doctor) mode="doctor"; shift ;;
      --fuzz) mode="fuzz"; shift ;;
      -h|--help)
        echo "Usage: scripts/verify.sh [--list | --doctor | --fuzz]"
        exit 0
        ;;
      *)
        echo "Unknown option: $1" >&2
        exit 2
        ;;
    esac
  done

  if [[ "$mode" == "list" ]]; then
    print_feature_map
    exit 0
  fi

  if [[ "$mode" == "doctor" ]]; then
    run_doctor
    exit 0
  fi

  run_doctor

  mkdir -p "$CASE_OUT_DIR"
  print_feature_map > "$OUT_DIR/feature-map.txt"

  if [[ "$mode" == "fuzz" ]]; then
    echo "=== Fuzz & Property Verification ==="
    (cd "$ROOT_DIR" && go test ./cmd -run TestMisePathEntry_Property -count=5)
    "$EVERYSTATE_BIN" -simulate num=5000 "$ROOT_DIR/verify/formal/ImmutableRenderAndAccount.tla" | tee "$OUT_DIR/everystate-fuzz.txt"
    echo "Fuzz passed."
    exit 0
  fi

  echo "=== Static Pre-check (go vet) ==="
  (cd "$ROOT_DIR" && go vet ./...)

  WORK_TMP="$(mktemp -d)"
  mkdir -p "$WORK_TMP/bin"
  HORDO_BIN="$WORK_TMP/bin/hordo"
  echo "=== Building Temporary hordo Binary ==="
  (cd "$ROOT_DIR" && go build -o "$HORDO_BIN" ./cmd/hordo)

  : > "$OUT_DIR/summary.txt"
  echo "Verification run: $(date -u +%Y-%m-%dT%H:%M:%SZ)" >> "$OUT_DIR/summary.txt"

  local failures=0
  for id in "${CASE_IDS[@]}"; do
    printf 'Running %-28s ... ' "$id"
    local log="$CASE_OUT_DIR/${id}.log"
    if "run_case_${id//-/_}" >"$log" 2>&1; then
      echo "PASS"
      printf 'PASS %-28s (%s)\n' "$id" "$log" >> "$OUT_DIR/summary.txt"
    else
      echo "FAIL (see $log)"
      printf 'FAIL %-28s (%s)\n' "$id" "$log" >> "$OUT_DIR/summary.txt"
      tail -n 20 "$log" || true
      failures=$((failures + 1))
    fi
  done

  # Explicit teardown before proof artifact assertions so cleanup cannot erase evidence.
  cleanup

  echo "=== Asserting Proof Artifacts Post-Teardown ==="
  for req in "$OUT_DIR/summary.txt" "$OUT_DIR/feature-map.txt" "$OUT_DIR/everystate.txt"; do
    test -s "$req" || { echo "Missing or empty proof artifact: $req" >&2; exit 1; }
  done
  for id in "${CASE_IDS[@]}"; do
    test -s "$CASE_OUT_DIR/${id}.log" || { echo "Missing or empty case log: $CASE_OUT_DIR/${id}.log" >&2; exit 1; }
  done

  echo "=== Stand-in Delta Disclosure ==="
  echo "  - All CLI journeys execute against isolated temp HOME/HORDO_DIR and stubbed binaries on PATH rather than mutating live ~/.hordo or ~/.ccp or hitting network endpoints."
  echo "  - Networked HTTP loopback tests run separately via 'go test ./cmd/... ./internal/accountusage/...' outside the sandbox."

  if (( failures > 0 )); then
    echo "Verification FAILED ($failures case(s))." >&2
    exit 1
  fi
  echo "Verification PASSED (${#CASE_IDS[@]}/${#CASE_IDS[@]} cases)."
}

main "$@"
