---
name: verify-account-rule-proofs
description: Formal Lean 4.34.1 verification of unbounded account-profile orthogonality, profileless binding normalization, global/profile rule precedence, zero-profile liveness, harness isolation, empty-profile auto-detect guard, and single-validation warnings. Load whenever editing `internal/profile/accounts.go`, `internal/config/ccp_config.go`, `cmd/account.go`, `cmd/account_ops.go`, or `cmd/run.go`.
disable-model-invocation: true
---

# Verify Account Rule Proofs

This skill verifies the algebraic invariants of `ccp`'s account-profile orthogonality and global/profile account rule precedence across **arbitrary unbounded** lists of accounts, profiles, pools, and rules using Lean 4.34.1 (stdlib only).

## Coverage & Sync State

- **Proof file:** `verify/formal/lean/AccountRuleProofs.lean` (`28` theorems, `0` `sorry`, standard axioms only, exit `0` with 0 warnings)
- **Universal post-fix theorems verified:**
  - `readBinding_profileless_normalizes`, `accountsBoundTo_never_profileless`, `global_rule_update_isolation`
  - `effectiveRule_profile_overrides_global`, `effectiveRule_global_when_profile_absent_or_empty`, `cli_overrides_profile_and_global`
  - `shim_profile_overrides_global`, `shim_global_applies_when_profile_rule_empty`, `shim_global_applies_when_profile_absent_profileless`
  - `prepareRunCmd_profileless_profile_overrides_global`, `prepareRunCmd_profileless_global_fallback`, `prepareRunCmd_profileless_no_profile_errors`
  - `claude_global_rule_safety`, `profileless_global_rule_accepts_matching_account`, `zero_profile_liveness_profileless_auto`, `zero_profile_liveness_profileless_named`, `zero_profile_claude_auto_always_fails`, `mixed_auto_no_claude_hijack`, `harness_isolation`
  - Post-fix regression theorems: `fixedGlobalRule_normalizes_empty_harness`, `fixed_auto_detect_honors_env_profile`, `fixed_detectAutoHarness_no_claude_hijack`, `fixed_apply_and_prepare_at_most_one_warning`, and `all_account_rule_theorems`.
- Historical v1 regression counterexamples (`*_counterexample`) are preserved alongside to ensure visibility into fixed bug classes.

## Run Verification

```sh
mise x http:lean@4.34.1 -- lean verify/formal/lean/AccountRuleProofs.lean
```

Confirm exit code `0`, zero warnings/errors, and that every `#print axioms` line prints only standard axioms (`propext`, `Classical.choice`, `Quot.sound`). To inspect the theorem DAG:

```sh
LEAN_SYSROOT=~/.local/share/mise/installs/http-lean/4.34.1 eleganchart lean verify/formal/lean/AccountRuleProofs.lean all_account_rule_theorems --preset formal --out /tmp/account-rule-lemmas
```
