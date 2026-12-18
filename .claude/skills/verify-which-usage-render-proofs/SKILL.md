---
name: verify-which-usage-render-proofs
description: Formal Lean 4.34.1 verification of workspace/shim precedence alignment (`which`, global shim, `--harness` shim), `accountusage.Pick` strict weak order and per-window freshness + missing-5h ordering, Codex auth partition / `--acct-` injectivity, Agy 64-char MCP bounds, and CRUD/doctor rule integrity. Load whenever editing `cmd/which.go`, `cmd/use.go`, `cmd/auto.go`, `cmd/doctor.go`, `internal/accountusage/accountusage.go`, `internal/profile/render_codex.go`, `internal/profile/agy_plugin.go`, or `internal/profile/codex.go`.
disable-model-invocation: true
---

# Verify `which`, Usage `Pick`, Render Isolation & CRUD Integrity Proofs

Three Lean 4.34.1 stdlib-only modules verify unbounded structural invariants across the fixed Go code (`0` `sorry`, `0` warnings, standard axioms only):

1. **`verify/formal/lean/WhichRunShimEquivalence.lean`** (`13` theorems):
   - Covers `cmd/auto.go`, `cmd/run.go`, `cmd/use.go`, `cmd/which.go`, `cmd/account.go`, `cmd/account_ops.go`.
   - Universal proofs: `ancestor_walk_nearest_wins`, `ancestor_walk_yaml_over_yml`, `harness_env_var_isolation`, `ccp_bypass_supremacy`, `precedence_lattice_strict`, `current_which_equals_current_shim`, `current_plain_which_matches_all_which`, `current_harness_shim_matches_global_when_active`, and umbrella `all_which_shim_theorems`.
   - Historical v1 regression counterexamples (`which_vs_global_shim_divergence_counterexample`, `nonexistent_env_profile_three_way_divergence_counterexample`, `legacy_harness_shim_skips_global_rule_counterexample`, `which_bypass_and_whitespace_counterexamples`) are retained for regression documentation.
2. **`verify/formal/lean/AccountUsagePickProofs.lean`** (`14` theorems / lemmas):
   - Covers `internal/accountusage/accountusage.go` (`windowAt`, `score` / `Pick`, `describeFor`).
   - Universal proofs: `rankLt_irrefl`, `rankLt_asymm`, `rankLt_trans`, `rankLt_total_comparable`, `pick_totality_and_error_soundness`, `rankLtFixed_irrefl`, `fixed_per_window_preserves_exhaustion`, `fixed_known_5h_beats_missing_5h`, and `all_usage_pick_theorems`.
3. **`verify/formal/lean/RenderIsolationAndIntegrity.lean`** (`9` theorems):
   - Covers `internal/profile/render_codex.go`, `internal/profile/accounts.go` (`ValidateAccountName` rejecting `--acct-` + `CodexRenderDirAccount`), `internal/profile/agy_plugin.go`, `internal/profile/codex.go`, `cmd/account.go` (`clearDanglingAccountRules`), `cmd/doctor.go` (`checkAccountsFrom`).
   - Universal proofs: `codex_render_auth_partition_zero_leak`, `injective_acct_encoding_prevents_collision`, `agy_ported_mcp_bounds_and_disjointness`, `codex_hop_prune_idempotent`, `crud_with_cleanup_preserves_state_valid`, `fixed_doctor_complete_iff_state_valid`, and `all_render_integrity_theorems`.

## Run Verification

```sh
mise x http:lean@4.34.1 -- lean verify/formal/lean/WhichRunShimEquivalence.lean
mise x http:lean@4.34.1 -- lean verify/formal/lean/AccountUsagePickProofs.lean
mise x http:lean@4.34.1 -- lean verify/formal/lean/RenderIsolationAndIntegrity.lean
```
