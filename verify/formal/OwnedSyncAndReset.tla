---- MODULE OwnedSyncAndReset ----
EXTENDS Naturals

VARIABLES diskState, tracked, pending, op

vars == <<diskState, tracked, pending, op>>

Init ==
  /\ diskState = "hordo_v1"
  /\ tracked = "v1"
  /\ pending = "none"
  /\ op = "init"

WriteAheadPending ==
  /\ op = "init"
  /\ diskState = "hordo_v1"
  /\ pending' = "v2"
  /\ op' = "pending_written"
  /\ UNCHANGED <<diskState, tracked>>

WriteDiskV2 ==
  /\ op = "pending_written"
  /\ diskState = "hordo_v1"
  /\ diskState' = "hordo_v2"
  /\ op' = "disk_written"
  /\ UNCHANGED <<tracked, pending>>

CrashBeforeFinalSave ==
  /\ op = "disk_written"
  /\ op' = "crashed"
  /\ UNCHANGED <<diskState, tracked, pending>>

RecoverPromotePending ==
  /\ op = "crashed"
  /\ pending = "v2"
  /\ diskState = "hordo_v2"
  /\ tracked' = "v2"
  /\ pending' = "none"
  /\ op' = "synced"
  /\ UNCHANGED <<diskState>>

FinalizeSyncState ==
  /\ op = "disk_written"
  /\ tracked' = "v2"
  /\ pending' = "none"
  /\ op' = "synced"
  /\ UNCHANGED <<diskState>>

UserHandEdits ==
  /\ op \in {"init", "synced"}
  /\ diskState \in {"hordo_v1", "hordo_v2"}
  /\ diskState' = "user_edit"
  /\ op' = "user_or_sync"
  /\ UNCHANGED <<tracked, pending>>

SyncSkipsUserEdit ==
  /\ op = "user_or_sync"
  /\ diskState = "user_edit"
  /\ op' = "synced"
  /\ UNCHANGED <<diskState, tracked, pending>>

ResetFiles ==
  /\ op \in {"init", "synced", "user_or_sync"}
  /\ diskState' = IF diskState \in {"hordo_v1", "hordo_v2"} THEN "absent" ELSE diskState
  /\ tracked' = "none"
  /\ pending' = "none"
  /\ op' = "reset_done"

Done ==
  /\ op = "reset_done"
  /\ UNCHANGED vars

Next ==
  \/ WriteAheadPending
  \/ WriteDiskV2
  \/ CrashBeforeFinalSave
  \/ RecoverPromotePending
  \/ FinalizeSyncState
  \/ UserHandEdits
  \/ SyncSkipsUserEdit
  \/ ResetFiles
  \/ Done

Spec == Init /\ [][Next]_vars
FairSpec == Spec /\ WF_vars(Next)

TypeOK ==
  /\ diskState \in {"absent", "hordo_v1", "hordo_v2", "user_edit"}
  /\ tracked \in {"none", "v1", "v2"}
  /\ pending \in {"none", "v2"}
  /\ op \in {"init", "pending_written", "disk_written", "crashed", "synced", "user_or_sync", "reset_done"}

UserEditNeverOverwritten ==
  (diskState = "user_edit") => ~(op \in {"pending_written", "disk_written"})

CrashPreservesOwnership ==
  (op = "crashed" /\ diskState = "hordo_v2") => (pending = "v2")

ResetLeavesUserFileIntact ==
  (op = "reset_done") => (diskState = "absent" \/ diskState = "user_edit")

ResetEventuallyCompletes == <>(op = "reset_done")
====
