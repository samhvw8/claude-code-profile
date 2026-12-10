---- MODULE AccountPoolLock ----
EXTENDS Naturals

\* Models concurrent pooled Claude account launches (`cmd/run.go`, `cmd/account_ops.go`)
\* racing with `ccp account remove` (`cmd/account.go`) around the per-account flock lock.

CONSTANTS Runners, Profiles, Accounts

ASSUME /\ Runners # {}
       /\ Profiles # {}
       /\ Accounts # {}

VARIABLES
    acctProfile,   \* [Accounts -> Profiles]: bound profile in .ccp-account.toml
    acctDeleted,   \* [Accounts -> BOOLEAN]: whether login/folder has been deleted
    acctHasToken,  \* [Accounts -> BOOLEAN]: valid setup-token available for token-run fallback
    lockHolder,    \* [Accounts -> {"none", "remover"} \cup Runners]: per-account flock holder
    runnerPC,      \* [Runners -> {"idle", "locked", "claimed_acct", "claimed_token", "running", "done"}]
    runnerReq,     \* [Runners -> {"none"} \cup Profiles]: requested profile for this run
    runnerAcct,    \* [Runners -> {"none"} \cup Accounts]: chosen account
    runnerMode,    \* [Runners -> {"none", "account", "token"}]: CLAUDE_CONFIG_DIR vs token-run folder
    removerPC,     \* {"idle", "locked", "removed", "aborted"}
    removerAcct    \* {"none"} \cup Accounts

vars == <<acctProfile, acctDeleted, acctHasToken, lockHolder,
          runnerPC, runnerReq, runnerAcct, runnerMode, removerPC, removerAcct>>

None == "none"

TypeOK ==
    /\ acctProfile \in [Accounts -> Profiles]
    /\ acctDeleted \in [Accounts -> BOOLEAN]
    /\ acctHasToken \in [Accounts -> BOOLEAN]
    /\ lockHolder \in [Accounts -> {None, "remover"} \cup Runners]
    /\ runnerPC \in [Runners -> {"idle", "locked", "claimed_acct", "claimed_token", "running", "done"}]
    /\ runnerReq \in [Runners -> {None} \cup Profiles]
    /\ runnerAcct \in [Runners -> {None} \cup Accounts]
    /\ runnerMode \in [Runners -> {None, "account", "token"}]
    /\ removerPC \in {"idle", "locked", "removed", "aborted"}
    /\ removerAcct \in {None} \cup Accounts

Init ==
    /\ acctProfile \in [Accounts -> Profiles]
    /\ acctDeleted = [a \in Accounts |-> FALSE]
    /\ acctHasToken \in [Accounts -> BOOLEAN]
    /\ lockHolder = [a \in Accounts |-> None]
    /\ runnerPC = [r \in Runners |-> "idle"]
    /\ runnerReq = [r \in Runners |-> None]
    /\ runnerAcct = [r \in Runners |-> None]
    /\ runnerMode = [r \in Runners |-> None]
    /\ removerPC = "idle"
    /\ removerAcct = None

\* Matches accountBusy (cmd/account_ops.go): checks live Claude processes using accountDir.
AccountProcessRunning(a) ==
    \E r \in Runners : runnerPC[r] = "running" /\ runnerAcct[r] = a /\ runnerMode[r] = "account"

\* Matches checkAccountNotBusy (cmd/account_ops.go): checks both accountDir and TokenRunDirs.
AnyAccountOrTokenProcessRunning(a) ==
    \E r \in Runners : runnerPC[r] = "running" /\ runnerAcct[r] = a

\* lockAccount(picked.Dir) in cmd/account_ops.go
RunnerLock(r, a, p) ==
    /\ runnerPC[r] = "idle"
    /\ lockHolder[a] = None
    /\ lockHolder' = [lockHolder EXCEPT ![a] = r]
    /\ runnerPC' = [runnerPC EXCEPT ![r] = "locked"]
    /\ runnerAcct' = [runnerAcct EXCEPT ![r] = a]
    /\ runnerReq' = [runnerReq EXCEPT ![r] = p]
    /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, runnerMode, removerPC, removerAcct>>

\* claimPooled: account already linked to requested profile -> keep direct account mode.
RunnerClaimSameProfile(r) ==
    LET a == runnerAcct[r]
    IN /\ runnerPC[r] = "locked"
       /\ ~acctDeleted[a]
       /\ acctProfile[a] = runnerReq[r]
       /\ runnerPC' = [runnerPC EXCEPT ![r] = "claimed_acct"]
       /\ runnerMode' = [runnerMode EXCEPT ![r] = "account"]
       /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, lockHolder, runnerReq, runnerAcct, removerPC, removerAcct>>

\* claimPooled + LinkAccount: account free -> relink .ccp-account.toml to requested profile.
RunnerClaimRelinkFree(r) ==
    LET a == runnerAcct[r]
    IN /\ runnerPC[r] = "locked"
       /\ ~acctDeleted[a]
       /\ acctProfile[a] # runnerReq[r]
       /\ ~AccountProcessRunning(a)
       /\ acctProfile' = [acctProfile EXCEPT ![a] = runnerReq[r]]
       /\ runnerPC' = [runnerPC EXCEPT ![r] = "claimed_acct"]
       /\ runnerMode' = [runnerMode EXCEPT ![r] = "account"]
       /\ UNCHANGED <<acctDeleted, acctHasToken, lockHolder, runnerReq, runnerAcct, removerPC, removerAcct>>

\* claimPooled + startTokenRun: account busy (or scan fails closed) and token valid -> token-run dir.
RunnerClaimTokenFallback(r) ==
    LET a == runnerAcct[r]
    IN /\ runnerPC[r] = "locked"
       /\ ~acctDeleted[a]
       /\ acctProfile[a] # runnerReq[r]
       /\ acctHasToken[a]
       /\ runnerPC' = [runnerPC EXCEPT ![r] = "claimed_token"]
       /\ runnerMode' = [runnerMode EXCEPT ![r] = "token"]
       /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, lockHolder, runnerReq, runnerAcct, removerPC, removerAcct>>

\* claimPooled fails (account deleted or busy without usable token) -> release lock.
RunnerClaimAbort(r) ==
    LET a == runnerAcct[r]
    IN /\ runnerPC[r] = "locked"
       /\ (acctDeleted[a] \/ (acctProfile[a] # runnerReq[r] /\ ~acctHasToken[a]))
       /\ lockHolder' = [lockHolder EXCEPT ![a] = None]
       /\ runnerPC' = [runnerPC EXCEPT ![r] = "done"]
       /\ runnerReq' = [runnerReq EXCEPT ![r] = None]
       /\ runnerAcct' = [runnerAcct EXCEPT ![r] = None]
       /\ runnerMode' = [runnerMode EXCEPT ![r] = None]
       /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, removerPC, removerAcct>>

\* runRunCmd (cmd/run.go): execCmd.Start() then immediately release() flock.
RunnerStartAndRelease(r) ==
    LET a == runnerAcct[r]
    IN /\ runnerPC[r] \in {"claimed_acct", "claimed_token"}
       /\ lockHolder' = [lockHolder EXCEPT ![a] = None]
       /\ runnerPC' = [runnerPC EXCEPT ![r] = "running"]
       /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, runnerReq, runnerAcct, runnerMode, removerPC, removerAcct>>

\* Spawned Claude session terminates.
RunnerFinish(r) ==
    /\ runnerPC[r] = "running"
    /\ runnerPC' = [runnerPC EXCEPT ![r] = "done"]
    /\ runnerReq' = [runnerReq EXCEPT ![r] = None]
    /\ runnerAcct' = [runnerAcct EXCEPT ![r] = None]
    /\ runnerMode' = [runnerMode EXCEPT ![r] = None]
    /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, lockHolder, removerPC, removerAcct>>

\* runAccountRemove (cmd/account.go): lockForLink(accountDir)
RemoverLock(a) ==
    /\ removerPC = "idle"
    /\ lockHolder[a] = None
    /\ lockHolder' = [lockHolder EXCEPT ![a] = "remover"]
    /\ removerPC' = "locked"
    /\ removerAcct' = a
    /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, runnerPC, runnerReq, runnerAcct, runnerMode>>

\* checkAccountNotBusy passes (no account or token process running) -> delete login/dirs & release.
RemoverDelete ==
    /\ removerPC = "locked"
    /\ ~acctDeleted[removerAcct]
    /\ ~AnyAccountOrTokenProcessRunning(removerAcct)
    /\ acctDeleted' = [acctDeleted EXCEPT ![removerAcct] = TRUE]
    /\ lockHolder' = [lockHolder EXCEPT ![removerAcct] = None]
    /\ removerPC' = "removed"
    /\ UNCHANGED <<acctProfile, acctHasToken, runnerPC, runnerReq, runnerAcct, runnerMode, removerAcct>>

\* checkAccountNotBusy rejects (process running or scan fails) -> release without deleting.
RemoverAbort ==
    /\ removerPC = "locked"
    /\ (acctDeleted[removerAcct] \/ AnyAccountOrTokenProcessRunning(removerAcct))
    /\ lockHolder' = [lockHolder EXCEPT ![removerAcct] = None]
    /\ removerPC' = "aborted"
    /\ UNCHANGED <<acctProfile, acctDeleted, acctHasToken, runnerPC, runnerReq, runnerAcct, runnerMode, removerAcct>>

Done ==
    /\ \A r \in Runners : runnerPC[r] = "done"
    /\ removerPC \in {"removed", "aborted"}
    /\ UNCHANGED vars

Next ==
    \/ (\E r \in Runners, a \in Accounts, p \in Profiles : RunnerLock(r, a, p))
    \/ (\E r \in Runners : RunnerClaimSameProfile(r))
    \/ (\E r \in Runners : RunnerClaimRelinkFree(r))
    \/ (\E r \in Runners : RunnerClaimTokenFallback(r))
    \/ (\E r \in Runners : RunnerClaimAbort(r))
    \/ (\E r \in Runners : RunnerStartAndRelease(r))
    \/ (\E r \in Runners : RunnerFinish(r))
    \/ (\E a \in Accounts : RemoverLock(a))
    \/ RemoverDelete
    \/ RemoverAbort
    \/ Done

Spec == Init /\ [][Next]_vars

\* Property 1: Every direct account session runs against the profile it requested (no silent relink under an active session).
NoRelinkWhileBusy ==
    \A r \in Runners :
        (runnerPC[r] = "running" /\ runnerMode[r] = "account") => acctProfile[runnerAcct[r]] = runnerReq[r]

\* Property 2: No running account or token-run session ever has its account deleted mid-flight.
NoRemoveWhileRunning ==
    \A r \in Runners :
        runnerPC[r] = "running" => ~acctDeleted[runnerAcct[r]]

\* Property 3: No runner holding an unstarted claim ever points to a deleted account.
NoClaimOnDeleted ==
    \A r \in Runners :
        runnerPC[r] \in {"claimed_acct", "claimed_token"} => ~acctDeleted[runnerAcct[r]]

====
