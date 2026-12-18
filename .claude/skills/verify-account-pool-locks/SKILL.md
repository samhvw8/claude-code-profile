---
name: verify-account-pool-locks
description: Formal TLA+ verification of concurrent pooled Claude account claims/relinking, token-run fallback, external sibling `.name.ccp-lock` serialization, token metadata consistency, and `ccp account remove` exclusion (`everystate` + Java TLC + `/statechart`). Load whenever editing `cmd/account_ops.go`, `cmd/run.go`, `cmd/account.go`, `cmd/account_lock_flock.go`, or `internal/profile/accounts.go` around locking, `claimPooled`, `accountBusy`, `checkAccountNotBusy`, `lockedActivationDirChecked`, `namedClaudeRunDir`, `runAccountToken`, or `runAccountRemove`.
disable-model-invocation: true
---

# Verify Account Pool Locks

This skill checks both the baseline pooled Claude locking protocol (`AccountPoolLock.tla`, passing + liveness-verified) and the deep external lock, relink, and token metadata protocol (`AccountLockInodeAndTokens.tla`, passing in both `everystate` and Java TLC).

## Coverage & Sync State

- **Model files:**
  - `verify/formal/AccountPoolLock.tla` (`AccountPoolLock.cfg`, `AccountPoolLock_Liveness.cfg`, `AccountPoolLock.view.json`)
  - `verify/formal/AccountLockInodeAndTokens.tla` (`AccountLockInodeAndTokens.cfg`, `AccountLockInodeAndTokens_Holding.cfg`, `AccountLockInodeAndTokens_Chart.cfg`, `AccountLockInodeAndTokens.view.json`)
- **Covered Go files & functions:**
  - `cmd/account_lock_flock.go`: `accountLockPath`, `lockFilePath`, `lockAccountDir`
  - `cmd/account_ops.go`: `lockForLink`, `lockForFile`, `lockedActivationDirChecked`, `pickPooledClaude`, `claimPooled`, `accountBusy`, `checkAccountNotBusy`, `namedClaudeRunDir`
  - `cmd/run.go`: `runRunCmd`, `prepareRunCmd` (`claudeMustExist`)
  - `cmd/account.go`: `runAccountRemove` (post-lock `Lstat`/harness/token re-read + `clearDanglingAccountRules`), `runAccountToken` (post-lock dir re-check & `--clear` order)
  - `internal/profile/accounts.go`: `LinkAccount`

## Properties Verified

| Spec | Property / Invariant | Status | Plain-English Promise |
|------|----------------------|--------|-----------------------|
| `AccountPoolLock.tla` | `NoRelinkWhileBusy`, `NoRemoveWhileRunning`, `NoClaimOnDeleted`, `TypeOK` | **Holds** (`398` distinct states, `everystate` + Java TLC) | Pooled direct-account Claude sessions stay on their requested profile and are never deleted mid-flight. |
| `AccountPoolLock_Liveness.cfg` | `EventualLockRelease`, `StartedRunnersTerminate`, `StartedRemoverTerminates` | **Holds** (`398` distinct states, Java TLC `FairSpec`) | No lock starvation or stuck actor once started under weak fairness. |
| `AccountLockInodeAndTokens.tla` | `NoRemoveWhileRunning`, `NoResurrectDeleted`, `NoRelinkActiveSession`, `TokenMetaConsistent`, `TypeOK` | **Holds** (`16,856` distinct states, `everystate` + Java TLC) | External `.name.ccp-lock` survives `rm -rf`; deleted folders are never resurrected via `LinkAccount`; `--relink` checks `accountBusy`; `token_created` matches Keychain state. |

## Run Verification

1. Baseline + deep safety checks (`everystate 0.4.12`, both exit `0`):
   ```sh
   everystate -config verify/formal/AccountPoolLock.cfg verify/formal/AccountPoolLock.tla
   everystate -config verify/formal/AccountLockInodeAndTokens.cfg verify/formal/AccountLockInodeAndTokens.tla
   everystate -config verify/formal/AccountLockInodeAndTokens_Holding.cfg verify/formal/AccountLockInodeAndTokens.tla
   ```
2. Java TLC safety + liveness cross-check (both exit `0`):
   ```sh
   java -XX:+UseParallelGC -cp ~/.local/share/mise/installs/http-tla2tools/1.7.4/tla2tools.jar tlc2.TLC -deadlock -workers 2 -config verify/formal/AccountLockInodeAndTokens.cfg verify/formal/AccountLockInodeAndTokens.tla
   java -XX:+UseParallelGC -cp ~/.local/share/mise/installs/http-tla2tools/1.7.4/tla2tools.jar tlc2.TLC -workers 2 -config verify/formal/AccountPoolLock_Liveness.cfg verify/formal/AccountPoolLock.tla
   ```
