/-
  PlanAndPickProofs.lean — Formal proofs for internal/plan.Resolve and
  internal/accountusage.Pick after the v3 brick refactor.
  Zero axioms beyond core Prop/Decidable, zero warnings, zero sorry.
-/

namespace HordoFormal

inductive HarnessKind where
  | claude | agy | codex | opencode | omp | pi
  deriving DecidableEq, Repr

inductive ProfileSource where
  | none | explicit | envVar | workspaceDir | global
  deriving DecidableEq, Repr

inductive RuleScope where
  | none | explicit | profile | global
  deriving DecidableEq, Repr

structure PlanInput where
  harness          : HarnessKind
  explicitProfile  : Option String
  explicitAccount  : Option String
  bypass           : Bool
  envVarProfile    : Option String
  workspaceProfile : Option String
  globalProfile    : Option String
  profileRule      : Option String
  globalRule       : Option String
  deriving DecidableEq, Repr

structure LaunchPlan where
  harness          : HarnessKind
  profile          : Option String
  source           : ProfileSource
  overrideProfile  : Option String
  overrideSource   : ProfileSource
  account          : Option String
  accountScope     : RuleScope
  deriving DecidableEq, Repr

def resolveOverride (inp : PlanInput) : Option String × ProfileSource :=
  if inp.bypass then
    (none, ProfileSource.none)
  else if inp.harness ≠ HarnessKind.claude then
    match inp.envVarProfile with
    | some p => (some p, ProfileSource.envVar)
    | none =>
      match inp.workspaceProfile with
      | some w => (some w, ProfileSource.workspaceDir)
      | none => (none, ProfileSource.none)
  else
    match inp.workspaceProfile with
    | some w => (some w, ProfileSource.workspaceDir)
    | none => (none, ProfileSource.none)

def resolvePlan (inp : PlanInput) : LaunchPlan :=
  let (ovrProf, ovrSrc) := resolveOverride inp
  let (effProf, effSrc) :=
    match inp.explicitProfile with
    | some p => (some p, ProfileSource.explicit)
    | none =>
      match ovrProf with
      | some o => (some o, ovrSrc)
      | none =>
        match inp.globalProfile with
        | some g => (some g, ProfileSource.global)
        | none => (none, ProfileSource.none)
  let (effAcct, acctSrc) :=
    match inp.explicitAccount with
    | some a => (some a, RuleScope.explicit)
    | none =>
      if inp.bypass then (none, RuleScope.none)
      else match inp.profileRule with
      | some r => (some r, RuleScope.profile)
      | none =>
        match inp.globalRule with
        | some g => (some g, RuleScope.global)
        | none => (none, RuleScope.none)
  { harness := inp.harness
    profile := effProf
    source := effSrc
    overrideProfile := ovrProf
    overrideSource := ovrSrc
    account := effAcct
    accountScope := acctSrc }

theorem bypass_clears_overrides_and_auto_rules (inp : PlanInput)
    (hb : inp.bypass = true) (hnoProf : inp.explicitProfile = none) (hnoAcct : inp.explicitAccount = none) :
    (resolvePlan inp).overrideProfile = none ∧
    (resolvePlan inp).account = none ∧
    (resolvePlan inp).profile = inp.globalProfile := by
  simp [resolvePlan, resolveOverride, hb, hnoProf, hnoAcct]
  cases inp.globalProfile <;> rfl

theorem env_override_beats_workspace_for_non_claude (inp : PlanInput)
    (hb : inp.bypass = false) (hnc : inp.harness ≠ HarnessKind.claude)
    (p : String) (he : inp.envVarProfile = some p) (hnoProf : inp.explicitProfile = none) :
    (resolvePlan inp).profile = some p ∧ (resolvePlan inp).source = ProfileSource.envVar := by
  simp [resolvePlan, resolveOverride, hb, hnc, he, hnoProf]

theorem claude_ignores_harness_env_override (inp : PlanInput)
    (hb : inp.bypass = false) (hc : inp.harness = HarnessKind.claude)
    (w : String) (hw : inp.workspaceProfile = some w) (hnoProf : inp.explicitProfile = none) :
    (resolvePlan inp).profile = some w ∧ (resolvePlan inp).source = ProfileSource.workspaceDir := by
  simp [resolvePlan, resolveOverride, hb, hc, hw, hnoProf]

theorem profile_rule_beats_global_rule (inp : PlanInput)
    (hb : inp.bypass = false) (hnoAcct : inp.explicitAccount = none)
    (r : String) (hr : inp.profileRule = some r) :
    (resolvePlan inp).account = some r ∧ (resolvePlan inp).accountScope = RuleScope.profile := by
  simp [resolvePlan, hb, hnoAcct, hr]

-- accountusage.Pick model (eligible live account selection by lowest utilization).
structure AcctCandidate where
  id                : Nat
  loggedIn          : Bool
  subscriptionEnded : Bool
  live              : Bool
  utilPct           : Nat
  deriving DecidableEq, Repr

def isEligible (c : AcctCandidate) : Bool :=
  c.loggedIn && !c.subscriptionEnded

def betterThan (a b : AcctCandidate) : Bool :=
  if a.live != b.live then a.live
  else if a.utilPct != b.utilPct then a.utilPct < b.utilPct
  else a.id < b.id

def pickBestAux (best : AcctCandidate) : List AcctCandidate → AcctCandidate
  | [] => best
  | c :: cs =>
    if betterThan c best then pickBestAux c cs else pickBestAux best cs

def pickBest (cs : List AcctCandidate) : Option AcctCandidate :=
  match cs.filter isEligible with
  | [] => none
  | e :: rest => some (pickBestAux e rest)

theorem pickBest_mem (cs : List AcctCandidate) (p : AcctCandidate)
    (hp : pickBest cs = some p) : p ∈ cs.filter isEligible := by
  unfold pickBest at hp
  cases h : cs.filter isEligible with
  | nil => simp [h] at hp
  | cons e rest =>
    simp [h] at hp
    have haux : ∀ (b : AcctCandidate) (xs : List AcctCandidate),
        (b ∈ e :: rest) → (∀ x ∈ xs, x ∈ e :: rest) → pickBestAux b xs ∈ e :: rest := by
      intro b xs hb hxs
      induction xs generalizing b with
      | nil => exact hb
      | cons y ys ih =>
        unfold pickBestAux
        split
        · exact ih y (hxs y (List.Mem.head ys)) (fun z hz => hxs z (List.Mem.tail y hz))
        · exact ih b hb (fun z hz => hxs z (List.Mem.tail y hz))
    subst hp
    exact haux e rest (List.Mem.head rest) (fun _ hz => List.Mem.tail e hz)

theorem pickBest_never_picks_ended_subscription (cs : List AcctCandidate) (p : AcctCandidate)
    (hp : pickBest cs = some p) : p.loggedIn = true ∧ p.subscriptionEnded = false := by
  have hmem := pickBest_mem cs p hp
  have hf := List.mem_filter.mp hmem
  simpa [isEligible, Bool.and_eq_true, Bool.not_eq_true'] using hf.2

theorem pickBest_total_when_eligible_nonempty (cs : List AcctCandidate)
    (hne : cs.filter isEligible ≠ []) : (pickBest cs).isSome = true := by
  unfold pickBest
  cases h : cs.filter isEligible with
  | nil => contradiction
  | cons _ _ => rfl

end HordoFormal
