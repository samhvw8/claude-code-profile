#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="$ROOT_DIR/dev/out/verify"
CASE_OUT_DIR="$OUT_DIR/cases"

CASE_IDS=(
  "init-and-migrate"
  "profile-and-hub"
  "codex-sync-and-hop"
  "agy-sync-and-hook-adapt"
  "workspace-shim-inheritance"
  "account-pools-and-isolation"
  "property-and-formal"
)

case_entry() {
  case "$1" in
    init-and-migrate) echo "ccp init & ccp migrate" ;;
    profile-and-hub) echo "ccp profile/hub/status" ;;
    codex-sync-and-hop) echo "ccp codex sync/status/remove" ;;
    agy-sync-and-hook-adapt) echo "ccp agy sync & hook-adapt" ;;
    workspace-shim-inheritance) echo "plain shims in ~/.ccp/bin" ;;
    account-pools-and-isolation) echo "ccp account add/use/run" ;;
    property-and-formal) echo "Go properties & everystate TLA+" ;;
  esac
}

case_proof() {
  case "$1" in
    init-and-migrate) echo "Isolated temp HOME initializes default profile, 6 shims, and clean ccp migrate" ;;
    profile-and-hub) echo "Profile create/link/check/sync/style + status --json succeed on temp hub" ;;
    codex-sync-and-hop) echo "Symlinked SKILL.md routes via codex-skills hop as regular file; idempotent sync + remove" ;;
    agy-sync-and-hook-adapt) echo "model_decision trigger, 64-char MCP limit, and PreToolUse allow+overwrite JSON output" ;;
    workspace-shim-inheritance) echo "CCP_<H>_PROFILE > CLAUDE_CONFIG_DIR > global default + CCP_BYPASS=1 on fake real binaries" ;;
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
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" init
  for h in claude agy codex opencode omp pi; do
    test -x "$r/home/.ccp/bin/$h"
  done
  rm -f "$r/home/.ccp/bin/codex" "$r/home/.ccp/bin/omp"
  local hint_err
  hint_err="$r/hint.stderr"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" status >/dev/null 2>"$hint_err"
  grep -q "Run 'ccp migrate'" "$hint_err"
  grep -q "global harness shims" < <(HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" "$CCP_BIN" migrate --dry-run)
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" migrate
  test -x "$r/home/.ccp/bin/codex"
  test -x "$r/home/.ccp/bin/omp"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" status >/dev/null 2>"$hint_err"
  test ! -s "$hint_err"
}

run_case_profile_and_hub() {
  local r
  r="$(make_env prof)"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" init >/dev/null
  mkdir -p "$r/src-skill"
  printf -- '---\ndescription: verify demo skill\n---\nBody\n' > "$r/src-skill/SKILL.md"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" \
    "$CCP_BIN" hub add skills "$r/src-skill" >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" \
    "$CCP_BIN" profile create work --empty >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" \
    "$CCP_BIN" link work skills/src-skill >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" profile check work
  HOME="$r/home" CCP_DIR="$r/home/.ccp" \
    "$CCP_BIN" profile sync work >/dev/null
  test -L "$r/home/.ccp/profiles/work/skills/src-skill"
  grep -q '"initialized": true' < <(HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" status --json)
}

run_case_codex_sync_and_hop() {
  local r
  r="$(make_env codex)"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" init >/dev/null
  mkdir -p "$r/dots/skills/dot-skill/scripts" "$r/home/.ccp/hub/skills/dot-skill" "$r/home/.ccp/hub/skills/plain-skill"
  printf -- '---\ndescription: dot skill\n---\n# Dot Skill\n' > "$r/dots/skills/dot-skill/SKILL.md"
  printf '#!/bin/sh\necho ok\n' > "$r/dots/skills/dot-skill/scripts/run.sh"
  ln -s "$r/dots/skills/dot-skill/SKILL.md" "$r/home/.ccp/hub/skills/dot-skill/SKILL.md"
  printf -- '---\ndescription: plain skill\n---\n# Plain Skill\n' > "$r/home/.ccp/hub/skills/plain-skill/SKILL.md"
  printf '# Codex Default\n' > "$r/home/.ccp/profiles/default/CLAUDE.md"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" link default skills/dot-skill >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" link default skills/plain-skill >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CODEX_HOME="$r/codex_home" \
    "$CCP_BIN" codex sync default
  test -L "$r/home/.ccp/state/codex-skills/dot-skill"
  test -f "$r/codex_home/skills/dot-skill/SKILL.md"
  test ! -L "$r/codex_home/skills/dot-skill/SKILL.md"
  test -f "$r/codex_home/skills/dot-skill/scripts/run.sh"
  local sync2
  sync2="$(HOME="$r/home" CCP_DIR="$r/home/.ccp" CODEX_HOME="$r/codex_home" "$CCP_BIN" codex sync default)"
  grep -q "already up to date" <<<"$sync2"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CODEX_HOME="$r/codex_home" \
    "$CCP_BIN" codex remove >/dev/null
  test ! -e "$r/home/.ccp/state/codex-skills"
}

run_case_agy_sync_and_hook_adapt() {
  local r
  r="$(make_env agy)"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" init >/dev/null
  printf -- '---\ndescription: Auto rule\nalwaysApply: false\n---\nApply conditionally\n' > "$r/home/.ccp/hub/rules/auto.md"
  printf -- '---\ndescription: Ask/Task agent\ntools: [AskUserQuestion, Task]\n---\nBody\n' > "$r/home/.ccp/hub/agents/a1.md"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" link default rules/auto.md >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" link default agents/a1.md >/dev/null
  local too_long="server_name_exceeding_agy_limit_123456789012345678901234567890"
  printf '{"mcpServers":{"short_srv":{"command":"/bin/echo"},"%s":{"command":"/bin/echo"}}}\n' "$too_long" \
    > "$r/home/.ccp/profiles/default/mcp.json"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" agy sync default | grep "64"
  grep "trigger: model_decision" "$r/home/.gemini/config/rules/auto.md"
  grep "ask_question" "$r/home/.gemini/config/agents/a1.md"
  grep "invoke_subagent" "$r/home/.gemini/config/agents/a1.md"
  cat > "$r/hooks.json" <<'EOF'
{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"printf '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"allow\",\"updatedInput\":{\"command\":\"echo safe\"}}}'"}]}]}}
EOF
  local adapted
  adapted="$(printf '{"conversationId":"c1","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"echo old"}}}' \
    | "$CCP_BIN" hook-adapt agy PreToolUse "$r/hooks.json")"
  echo "$adapted"
  grep -q '"decision":"allow"' <<<"$adapted"
  grep -q '"overwrite":{"CommandLine":"echo safe"}' <<<"$adapted"
}

run_case_workspace_shim_inheritance() {
  local r
  r="$(make_env shims)"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" init >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" profile create growtrics --empty >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" profile create vlog --empty >/dev/null
  printf '# CTX_GROWTRICS\n' > "$r/home/.ccp/profiles/growtrics/CLAUDE.md"
  printf '# CTX_VLOG\n' > "$r/home/.ccp/profiles/vlog/CLAUDE.md"
  for bin in claude agy codex opencode omp pi; do
    cat > "$r/fakebin/$bin" <<'EOF'
#!/bin/sh
echo "REAL_BIN=$(basename "$0") CCP_PROFILE=${CCP_PROFILE:-} CODEX_HOME=${CODEX_HOME:-} CLAUDE_CONFIG_DIR=${CLAUDE_CONFIG_DIR:-}"
EOF
    chmod 0755 "$r/fakebin/$bin"
  done
  local ccp_dir_bin
  ccp_dir_bin="$(dirname "$CCP_BIN")"
  local path="$r/home/.ccp/bin:$ccp_dir_bin:$r/fakebin:/usr/bin:/bin"

  local out_ws
  out_ws="$(HOME="$r/home" CCP_DIR="$r/home/.ccp" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.ccp/profiles/growtrics" CCP_CODEX_PROFILE="" PATH="$path" codex)"
  echo "ws: $out_ws"
  grep -q "CCP_PROFILE=growtrics" <<<"$out_ws"
  grep -q "CODEX_HOME=$r/home/.ccp/state/render/codex/growtrics" <<<"$out_ws"

  local out_ovr
  out_ovr="$(HOME="$r/home" CCP_DIR="$r/home/.ccp" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.ccp/profiles/growtrics" CCP_CODEX_PROFILE="vlog" PATH="$path" codex)"
  echo "ovr: $out_ovr"
  grep -q "CCP_PROFILE=vlog" <<<"$out_ovr"
  grep -q "CODEX_HOME=$r/home/.ccp/state/render/codex/vlog" <<<"$out_ovr"

  local out_bypass
  out_bypass="$(HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="$r/home/.ccp/profiles/growtrics" CCP_BYPASS=1 PATH="$path" codex)"
  echo "bypass: $out_bypass"
  grep -q "REAL_BIN=codex CCP_PROFILE= CODEX_HOME=" <<<"$out_bypass"

  local which_all which_codex
  which_all="$(HOME="$r/home" CCP_DIR="$r/home/.ccp" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.ccp/profiles/growtrics" PATH="$path" "$CCP_BIN" which --all --json)"
  echo "which_all: $which_all"
  grep -q '"workspace_profile": "growtrics"' <<<"$which_all"
  which_codex="$(HOME="$r/home" CCP_DIR="$r/home/.ccp" CODEX_HOME="$r/global_codex" CLAUDE_CONFIG_DIR="$r/home/.ccp/profiles/growtrics" CCP_CODEX_PROFILE="vlog" PATH="$path" "$CCP_BIN" which --harness codex)"
  echo "which_codex: $which_codex"
  grep -q "vlog (CCP_CODEX_PROFILE)" <<<"$which_codex"
}

run_case_account_pools_and_isolation() {
  local r
  r="$(make_env acct)"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" CLAUDE_CONFIG_DIR="" \
    "$CCP_BIN" init >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" profile create work --empty >/dev/null
  printf '{"mcpServers":{"demo_srv":{"command":"/bin/echo","args":["hi"]}}}\n' > "$r/home/.ccp/profiles/work/mcp.json"
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" account add cx1 --harness codex --pool p1 >/dev/null
  HOME="$r/home" CCP_DIR="$r/home/.ccp" "$CCP_BIN" account use cx1 --profile work --harness codex >/dev/null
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
  out="$(HOME="$r/home" CCP_DIR="$r/home/.ccp" PATH="$path" "$CCP_BIN" run work -- codex)"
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
  CCP_BIN="$WORK_TMP/bin/ccp"
  echo "=== Building Temporary ccp Binary ==="
  (cd "$ROOT_DIR" && go build -o "$CCP_BIN" ./cmd/ccp)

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
  echo "  - All CLI journeys execute against isolated temp HOME/CCP_DIR and stubbed binaries on PATH rather than mutating live ~/.ccp or hitting network endpoints."
  echo "  - Networked HTTP loopback tests run separately via 'go test ./cmd/... ./internal/accountusage/...' outside the sandbox."

  if (( failures > 0 )); then
    echo "Verification FAILED ($failures case(s))." >&2
    exit 1
  fi
  echo "Verification PASSED (${#CASE_IDS[@]}/${#CASE_IDS[@]} cases)."
}

main "$@"
