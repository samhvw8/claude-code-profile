---
name: verify-unbound-account-lifecycle
description: Formal TLA+ verification of concurrent unbound `agy` and `codex` launches, profile orthogonality, nested render locks, harness-swap TOCTOU, atomic auth symlinks, and `ccp account remove` exclusion (`everystate` + Java TLC + `/statechart`). Load whenever editing `cmd/run.go`, `cmd/account.go`, `cmd/account_ops.go`, `internal/profile/render.go`, `internal/profile/render_agy.go`, or `internal/profile/render_codex.go`.
disable-model-invocation: true
---

# Verify Unbound Account Lifecycle

This skill checks both the baseline unbound `agy`/`codex` lifecycle (`UnboundAccountLifecycle.tla`, passing + liveness-verified) and the deep render-lock, harness re-check, and atomic symlink protocol (`UnboundRenderAndHarnessRaces.tla`, passing in both `everystate` and Java TLC).

## Coverage & Sync State

- **Model files:**
  - `verify/formal/UnboundAccountLifecycle.tla` (`UnboundAccountLifecycle.cfg`, `UnboundAccountLifecycle_Holding.cfg`, `UnboundAccountLifecycle_Chart.cfg`, `UnboundAccountLifecycle_Liveness.cfg`, `UnboundAccountLifecycle.view.json`)
  - `verify/formal/UnboundRenderAndHarnessRaces.tla` (`UnboundRenderAndHarnessRaces.cfg`, `UnboundRenderAndHarnessRaces_Holding.cfg`, `UnboundRenderAndHarnessRaces_Chart.cfg`, `UnboundRenderAndHarnessRaces.view.json`)
- **Covered Go files & functions:**
  - `cmd/run.go`: `prepareRunCmd` (`agy`/`codex` post-lock `actualHarness`, `isAuto` login re-check)
  - `cmd/account.go`: `runAccountAdd` (external lock), `runAccountRemove` (post-lock harness/busy check + `RemoveCodexAccountRenders` + `clearDanglingAccountRules`)
  - `cmd/account_ops.go`: `lockForLink`, `accountHasLogin`, `codexAccountBusy` (`CodexRenderDirAccount`)
  - `internal/profile/render.go`, `render_codex.go`, `account_tokens.go`: `lockRenderDir`, `atomicSymlink`, `RemoveCodexAccountRenders`, profileless codex render lock

## Properties Verified

| Spec | Property / Invariant | Status | Plain-English Promise |
|------|----------------------|--------|-----------------------|
| `UnboundAccountLifecycle.tla` | `NoRemoveWhileRunning`, `NoAgyRemoveWhileRunning`, `NoLaunchOnDeleted`, `ProfileOrthogonality`, `TypeOK` | **Holds** (`2,280` distinct states, `everystate` + Java TLC) | Locked `agy`/`codex` runs keep profile orthogonality and are not removed mid-flight. |
| `UnboundAccountLifecycle_Liveness.cfg` | `EventualLockRelease`, `StartedRunnersTerminate`, `StartedRemoverTerminates` | **Holds** (`2,280` distinct states, Java TLC `FairSpec`) | Lock holders and active runners terminate without starvation. |
| `UnboundRenderAndHarnessRaces.tla` | `NoABBADeadlock`, `NoLaunchOnWrongHarness`, `NoUnlockedRemoveOnRecreated`, `NoConcurrentUnlockedRender`, `NoLiveRenderUnlink`, `NoAutoLaunchOnLoggedOut`, `NoRenderRemovedWhileRunning`, `TypeOK` | **Holds** (`9,851` distinct states, `everystate` + Java TLC) | Post-lock harness/login re-checks, locked `account add`, all-mode `renderLockDir`, `atomicSymlink`, and live codex render checks eliminate every modeled race without lock inversion. |

## Run Verification

```sh
everystate -config verify/formal/UnboundAccountLifecycle.cfg verify/formal/UnboundAccountLifecycle.tla
everystate -config verify/formal/UnboundRenderAndHarnessRaces.cfg verify/formal/UnboundRenderAndHarnessRaces.tla
everystate -config verify/formal/UnboundRenderAndHarnessRaces_Holding.cfg verify/formal/UnboundRenderAndHarnessRaces.tla
java -XX:+UseParallelGC -cp ~/.local/share/mise/installs/http-tla2tools/1.7.4/tla2tools.jar tlc2.TLC -workers 2 -config verify/formal/UnboundAccountLifecycle_Liveness.cfg verify/formal/UnboundAccountLifecycle.tla
```
