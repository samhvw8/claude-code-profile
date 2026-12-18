---
name: verify-profile-activation-and-reset
description: Formal TLA+ verification of `swapSymlink` races, `switchToProfile` global switch lock + pre-swap settings sync, write-ahead copy-state `Pending` persistence, Codex skill hop-symlink ordering, and `ccp init`/`ccp reset` filesystem transactions (`everystate` + Java TLC + `/statechart`). Load whenever editing `internal/symlink/symlink_unix.go`, `cmd/use.go`, `internal/profile/settings_generator.go`, `internal/profile/opencode.go`, `internal/profile/codex.go`, `internal/profile/agy.go`, `internal/profile/render.go`, `internal/migration/migrator.go`, `internal/migration/rollback.go`, `internal/migration/resetter.go`, or `cmd/reset.go`.
disable-model-invocation: true
---

# Verify Profile Activation, Sync & Init/Reset Transactions

This skill verifies two transactional filesystem protocols in `ccp`, both passing all safety invariants in `everystate 0.4.12` and Java TLC `1.7.4`:
1. **`verify/formal/ProfileActivationAndSync.tla`**: concurrent `swapSymlink` (`internal/symlink/symlink_unix.go`), `switchToProfile` (`cmd/use.go`), `writeJSONFile` (`internal/profile/settings_generator.go`), `syncCopiesPersist` (`internal/profile/opencode.go`, `codex.go`, `agy.go`, `render.go`), and `codexSyncSkills` (`internal/profile/codex.go`).
2. **`verify/formal/InitResetTransaction.tla`**: `Migrator.Execute` (`internal/migration/migrator.go`, `rollback.go`) and `Resetter.Execute` (`internal/migration/resetter.go`, `cmd/reset.go`).

## Properties Verified

| Spec | Invariant | Status | Plain-English Guarantee |
|------|-----------|--------|-------------------------|
| `ProfileActivationAndSync.tla` | `NoDanglingCodexSkillLink` | **Holds** (`2,117` states) | `codexSyncSkills` links skills BEFORE pruning stale hop links, and updates hops via `atomicSymlink`. |
| `ProfileActivationAndSync.tla` | `NoSymlinkTmpHijack` & `NoEnoentOnSwap` | **Holds** (`2,117` states) | `swapSymlink` uses unique `<path>.tmp.<pid>.<seq>` symlinks, preventing concurrent collisions. |
| `ProfileActivationAndSync.tla` | `SwitchTransactionAtomicOnCrash` | **Holds** (`2,117` states) | `switchToProfile` holds `global-switch.lock` and runs `ApplySettings` on target BEFORE flipping `~/.claude`. |
| `ProfileActivationAndSync.tla` | `NoFalseUserEditAfterCrash` | **Holds** (`2,117` states) | `syncCopiesPersist` writes write-ahead `Pending` hashes (promoting confirmed `Pending` hashes first) before writing files, and `settings.json`/snapshots use atomic rename. |
| `InitResetTransaction.tla` | `NoPermanentDataLossOnInit` | **Holds** (`19` states) | `Migrator` records `rollback.AddMove` on all moves and stages `~/.claude` to `.init-bak` around `symMgr.Create`. |
| `InitResetTransaction.tla` | `NoAbsentClaudeOnResetFail` | **Holds** (`19` states) | `Resetter` stages `Chmod` + atomic `rewriteSettingsHooksAt` on `tempDir` before unlinking `~/.claude`, and restores the raw symlink if `os.Rename` fails. |
| `InitResetTransaction.tla` | `NoDanglingHarnessLinksAfterReset` | **Holds** (`19` states) | `Resetter.BeforeRemoveCcp` tears down external harness links while `~/.ccp/state` still exists before deleting `~/.ccp`. |

## Run Verification

```sh
everystate -config verify/formal/ProfileActivationAndSync.cfg verify/formal/ProfileActivationAndSync.tla
everystate -config verify/formal/InitResetTransaction.cfg verify/formal/InitResetTransaction.tla
java -XX:+UseParallelGC -cp ~/.local/share/mise/installs/http-tla2tools/1.7.4/tla2tools.jar tlc2.TLC -deadlock -workers 2 -config verify/formal/ProfileActivationAndSync.cfg verify/formal/ProfileActivationAndSync.tla
java -XX:+UseParallelGC -cp ~/.local/share/mise/installs/http-tla2tools/1.7.4/tla2tools.jar tlc2.TLC -deadlock -workers 2 -config verify/formal/InitResetTransaction.cfg verify/formal/InitResetTransaction.tla
```
