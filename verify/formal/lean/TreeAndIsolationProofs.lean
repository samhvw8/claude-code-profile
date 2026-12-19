/-
  TreeAndIsolationProofs.lean — Formal proofs for internal/tree (ImmutableStore,
  OwnedSyncer) and harness/account isolation invariants after the v3 refactor.
  Zero warnings, zero sorry.
-/

namespace HordoTreeFormal

-- Content-addressed immutable snapshot naming: distinct hashes produce distinct snapshot paths.
structure SnapshotPath where
  baseDir : String
  prefixName : String
  digest : String
  deriving DecidableEq, Repr

def materializePath (baseDir prefixName digest : String) : String :=
  baseDir ++ "/" ++ prefixName ++ "--" ++ digest

theorem distinct_digest_disjoint_path (b p d1 d2 : String) (hne : d1 ≠ d2) :
    materializePath b p d1 ≠ materializePath b p d2 := by
  intro heq
  apply hne
  unfold materializePath at heq
  have hchars := congrArg String.toList heq
  simp only [String.toList_append] at hchars
  exact String.ext (List.append_cancel_left hchars)

-- OwnedSyncer file state and non-destructive policy.
inductive DiskSlot where
  | absent
  | userFile
  | owned (hash : Nat)
  deriving DecidableEq, Repr

structure SyncState where
  tracked : Option Nat
  pending : Option Nat
  deriving DecidableEq, Repr

def canMutateDisk (disk : DiskSlot) (st : SyncState) : Bool :=
  match disk with
  | DiskSlot.absent => true
  | DiskSlot.userFile => false
  | DiskSlot.owned h =>
    (st.tracked == some h) || (st.pending == some h)

def syncSlot (wantHash : Nat) (disk : DiskSlot) (st : SyncState) : DiskSlot × SyncState :=
  if canMutateDisk disk st then
    (DiskSlot.owned wantHash, { tracked := some wantHash, pending := none })
  else
    (disk, st)

def resetSlot (disk : DiskSlot) (st : SyncState) : DiskSlot × SyncState :=
  match disk with
  | DiskSlot.userFile => (DiskSlot.userFile, { tracked := none, pending := none })
  | DiskSlot.absent => (DiskSlot.absent, { tracked := none, pending := none })
  | DiskSlot.owned h =>
    if (st.tracked == some h) || (st.pending == some h) then
      (DiskSlot.absent, { tracked := none, pending := none })
    else
      (DiskSlot.owned h, { tracked := none, pending := none })

theorem sync_never_clobbers_user_file (wantHash : Nat) (st : SyncState) :
    (syncSlot wantHash DiskSlot.userFile st).1 = DiskSlot.userFile := by
  rfl

theorem sync_never_clobbers_untracked_owned_edit (wantHash editHash : Nat) (st : SyncState)
    (ht : st.tracked ≠ some editHash) (hp : st.pending ≠ some editHash) :
    (syncSlot wantHash (DiskSlot.owned editHash) st).1 = DiskSlot.owned editHash := by
  have h1 : (st.tracked == some editHash) = false := by
    cases h : st.tracked <;> simp_all
  have h2 : (st.pending == some editHash) = false := by
    cases h : st.pending <;> simp_all
  simp [syncSlot, canMutateDisk, h1, h2]

theorem reset_leaves_user_file_intact (st : SyncState) :
    (resetSlot DiskSlot.userFile st).1 = DiskSlot.userFile := by
  rfl

-- Same-profile Claude binding and unbound agy/codex isolation (no cross-profile relink).
inductive Binding where
  | claude (profile : String)
  | agy
  | codex
  deriving DecidableEq, Repr

def canRunClaudeOnProfile (b : Binding) (targetProfile : String) : Bool :=
  match b with
  | Binding.claude p => p == targetProfile
  | _ => false

theorem claude_never_uses_other_profile_account (p1 p2 : String) (hne : p1 ≠ p2) :
    canRunClaudeOnProfile (Binding.claude p1) p2 = false := by
  simp [canRunClaudeOnProfile, beq_false_of_ne hne]

theorem profileless_accounts_cannot_run_claude (target : String) :
    canRunClaudeOnProfile Binding.agy target = false ∧
    canRunClaudeOnProfile Binding.codex target = false := by
  simp [canRunClaudeOnProfile]

end HordoTreeFormal
