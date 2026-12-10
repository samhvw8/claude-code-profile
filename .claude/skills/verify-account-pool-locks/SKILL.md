---
name: verify-account-pool-locks
description: Formal TLA+ verification of concurrent pooled Claude account claims/relinking, token-run fallback, and `ccp account remove` exclusion (`everystate` + `/statechart`). Load whenever editing `cmd/account_ops.go`, `cmd/run.go`, or `cmd/account.go` around locking, `claimPooled`, `accountBusy`, `checkAccountNotBusy`, `lockedActivationDir`, or `runAccountRemove`.
disable-model-invocation: true
---

# Verify Account Pool Locks

This skill checks the concurrent locking protocol that lets multiple `ccp run --account auto:<pool>` sessions share or relink pooled Claude accounts while `ccp account remove` runs concurrently without corrupting an active session.

## Coverage & Sync Commit

- **Sync commit:** `3a4d3fa6b6405bc8ac1cca0e7a950572276cf3f2` (`v0.69.0`)
- **Model files:**
  - `verify/formal/AccountPoolLock.tla`
  - `verify/formal/AccountPoolLock.cfg`
- **Covered Go files & functions:**
  - `cmd/account_ops.go`: `lockAccount`, `lockForLink`, `lockedActivationDir`, `pickPooledClaude`, `claimPooled`, `scanClaudeProcesses`, `accountBusy`, `checkAccountNotBusy`
  - `cmd/run.go`: `runRunCmd` (holds `.ccp-relink.lock` across `execCmd.Start()`, then calls `release()`)
  - `cmd/account.go`: `runAccountRemove` (holds `lockForLink(accountDir)` across `TokenRunDirs`, `checkAccountNotBusy`, and deletion)

If any covered function above changed in `git diff 3a4d3fa6b6405bc8ac1cca0e7a950572276cf3f2..HEAD -- cmd/account_ops.go cmd/run.go cmd/account.go`, inspect the diff and update `verify/formal/AccountPoolLock.tla` before moving the sync commit forward.

## Properties Verified

| Invariant | Plain-English Promise | Harm Prevented |
|-----------|-----------------------|----------------|
| `NoRelinkWhileBusy` | Every live direct-account Claude session runs against the exact profile it requested. | Relinking `.ccp-account.toml` out from under a started `CLAUDE_CONFIG_DIR` session, causing later tool/session reads or refreshes to mix profiles. |
| `NoRemoveWhileRunning` | No running account session or token-run session ever has its account deleted mid-flight. | Deleting Keychain credentials, `.credentials.json`, or token-run dirs while Claude Code is still running on them. |
| `NoClaimOnDeleted` | No runner holding an unstarted claim after locking operates on a deleted account. | Starting a newly spawned process against a directory whose binding/credentials were just deleted. |
| `TypeOK` & deadlock freedom | All state transitions stay well-typed and reach clean completion (`Done`). | Hung lock holders or stuck protocol states. |

## Scope & Bounds

- **Bounds checked:** `Runners = {"r1", "r2"}`, `Profiles = {"p1", "p2"}`, `Accounts = {"a1"}`. Exhaustive BFS checks all `4` initial configurations (all initial profile bindings and token presence combinations), `398` distinct reachable states, up to depth `11`.
- **Assumptions & omissions:**
  - Models a single shared `CODEX`/Claude host process table where any spawned `execCmd.Start()` process is immediately observable by `scanClaudeProcesses` unless scan fails closed (in which case both `accountBusy` and `checkAccountNotBusy` fail closed by returning `true`).
  - Does **not** model external manual `rm -rf ~/.ccp/accounts/<name>` outside `ccp` or broken flock filesystems (`errNoFileLock`, where locking degrades to no-op).
  - Does **not** model `agy` or `codex` account runs directly, because those never relink `.ccp-account.toml` across profiles on `auto:<pool>`.

## Run Verification

1. Ensure `everystate` is installed:
   ```sh
   command -v everystate || mise use -g github:mattzcarey/everystate
   ```
2. Run exhaustive TLC-compatible model checking:
   ```sh
   everystate verify/formal/AccountPoolLock.tla
   ```
   *(Quick randomized check: `everystate -simulate num=5000 verify/formal/AccountPoolLock.tla`.)*
3. Visualize transitions or inspect any counterexample in plain English with `/statechart` (pass `verify/formal/AccountPoolLock.tla` and write output into a scratch directory outside the repo).

## Interpreting Failures & Updating

- **Exit code 12 (invariant violated):** Read the counterexample trace with `/statechart`.
  - **Real code/protocol bug:** If the model accurately matches your Go change and `everystate` finds a trace breaking `NoRelinkWhileBusy`, `NoRemoveWhileRunning`, or `NoClaimOnDeleted`, fix the Go locking or busy-check code — **never** weaken the invariant.
  - **Modeling error:** If the trace executes a transition that cannot occur in Go (for example, missing guard from a new helper check), tighten only the matching action predicate in `verify/formal/AccountPoolLock.tla` and cite the exact Go line range.
- **Intended protocol change:** Update `verify/formal/AccountPoolLock.tla` so each action matches the Go atomic steps, verify with a scratch broken mutation that the invariants still fail on bugs, run `everystate verify/formal/AccountPoolLock.tla` to `0` errors, then advance **Sync commit** above to the new `HEAD` SHA.
