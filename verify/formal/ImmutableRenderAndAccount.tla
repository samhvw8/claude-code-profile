---- MODULE ImmutableRenderAndAccount ----
EXTENDS Naturals

VARIABLES pubPC, snapPresent, halfWritten, lockHolder, acctAlive, runPC, remPC

vars == <<pubPC, snapPresent, halfWritten, lockHolder, acctAlive, runPC, remPC>>

Init ==
  /\ pubPC = "idle"
  /\ snapPresent = FALSE
  /\ halfWritten = FALSE
  /\ lockHolder = "none"
  /\ acctAlive = TRUE
  /\ runPC = "idle"
  /\ remPC = "idle"

StageSnapshot ==
  /\ pubPC = "idle"
  /\ pubPC' = "staged"
  /\ UNCHANGED <<snapPresent, halfWritten, lockHolder, acctAlive, runPC, remPC>>

AtomicPublish ==
  /\ pubPC = "staged"
  /\ snapPresent' = TRUE
  /\ pubPC' = "published"
  /\ UNCHANGED <<halfWritten, lockHolder, acctAlive, runPC, remPC>>

FastStatHit ==
  /\ pubPC = "idle"
  /\ snapPresent
  /\ pubPC' = "hit"
  /\ UNCHANGED <<snapPresent, halfWritten, lockHolder, acctAlive, runPC, remPC>>

RunnerAcquireLock ==
  /\ runPC = "idle"
  /\ snapPresent
  /\ lockHolder = "none"
  /\ lockHolder' = "runner"
  /\ runPC' = "locked"
  /\ UNCHANGED <<pubPC, snapPresent, halfWritten, acctAlive, remPC>>

RunnerCheckAndStart ==
  /\ runPC = "locked"
  /\ lockHolder = "runner"
  /\ IF acctAlive
       THEN /\ runPC' = "starting"
            /\ UNCHANGED lockHolder
       ELSE /\ runPC' = "done"
            /\ lockHolder' = "none"
  /\ UNCHANGED <<pubPC, snapPresent, halfWritten, acctAlive, remPC>>

RunnerReleaseLock ==
  /\ runPC = "starting"
  /\ lockHolder = "runner"
  /\ lockHolder' = "none"
  /\ runPC' = "done"
  /\ UNCHANGED <<pubPC, snapPresent, halfWritten, acctAlive, remPC>>

RemoverAcquireLock ==
  /\ remPC = "idle"
  /\ lockHolder = "none"
  /\ lockHolder' = "remover"
  /\ remPC' = "locked"
  /\ UNCHANGED <<pubPC, snapPresent, halfWritten, acctAlive, runPC>>

RemoverDeleteAndUnlock ==
  /\ remPC = "locked"
  /\ lockHolder = "remover"
  /\ acctAlive' = FALSE
  /\ lockHolder' = "none"
  /\ remPC' = "done"
  /\ UNCHANGED <<pubPC, snapPresent, halfWritten, runPC>>

PruneIdleSnapshot ==
  /\ snapPresent
  /\ pubPC \in {"published", "hit"}
  /\ runPC = "done"
  /\ remPC = "done"
  /\ snapPresent' = FALSE
  /\ UNCHANGED <<pubPC, halfWritten, lockHolder, acctAlive, runPC, remPC>>

Done ==
  /\ pubPC \in {"published", "hit"}
  /\ runPC = "done"
  /\ remPC = "done"
  /\ UNCHANGED vars

Next ==
  \/ StageSnapshot
  \/ AtomicPublish
  \/ FastStatHit
  \/ RunnerAcquireLock
  \/ RunnerCheckAndStart
  \/ RunnerReleaseLock
  \/ RemoverAcquireLock
  \/ RemoverDeleteAndUnlock
  \/ PruneIdleSnapshot
  \/ Done

Spec == Init /\ [][Next]_vars
FairSpec == Spec /\ WF_vars(Next)

TypeOK ==
  /\ pubPC \in {"idle", "staged", "published", "hit"}
  /\ snapPresent \in BOOLEAN
  /\ halfWritten \in BOOLEAN
  /\ lockHolder \in {"none", "runner", "remover"}
  /\ acctAlive \in BOOLEAN
  /\ runPC \in {"idle", "locked", "starting", "done"}
  /\ remPC \in {"idle", "locked", "done"}

NoHalfWrittenSnapshot == ~halfWritten
MutexLock == ~(runPC \in {"locked", "starting"} /\ remPC = "locked")
NoStartAfterRemove == (runPC = "starting") => acctAlive
ActiveSnapshotNeverPruned == (runPC \in {"locked", "starting"}) => snapPresent
DeletedOnlyAfterLock == (~acctAlive) => (remPC = "done")

PublishCompletes == <>(pubPC \in {"published", "hit"})
LifecycleFinishes == <>(runPC = "done" /\ remPC = "done")
====
