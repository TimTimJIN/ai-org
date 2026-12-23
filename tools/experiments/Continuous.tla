--------------------------- MODULE Continuous ---------------------------
EXTENDS Naturals, FiniteSets
CONSTANT Defect
VARIABLES owners, stopped, phase, approved, epoch
v == <<owners, stopped, phase, approved, epoch>>
\* Toggle on each start. The state space is finite but retries have no cap.
Init == /\ owners = {} /\ stopped = FALSE /\ phase = "ready"
        /\ approved = FALSE /\ epoch = FALSE
Start == /\ (phase = "ready" \/ (Defect = "replay" /\ phase = "unknown"))
         /\ (~stopped \/ Defect = "stop") /\ owners = {}
         /\ IF Defect = "race" THEN owners' = {"old","new"}
            ELSE \E a \in {"old","new"} : owners' = {a}
         /\ phase' = "running" /\ epoch' = ~epoch
         /\ UNCHANGED <<approved,stopped>>
Stop == /\ ~stopped /\ stopped' = TRUE /\ UNCHANGED <<phase,approved,epoch,owners>>
\* Only the user can resume or approve. Neither action is assumed fair.
Resume == /\ stopped /\ stopped' = FALSE /\ UNCHANGED <<phase,approved,epoch,owners>>
Crash == /\ phase = "running" /\ phase' = "unknown" /\ owners' = {}
         /\ UNCHANGED <<stopped,approved,epoch>>
Reconcile == /\ phase = "unknown" /\ ~stopped
             /\ phase' \in {"verified","failed"}
             /\ UNCHANGED <<owners,approved,epoch,stopped>>
Correct == /\ phase = "failed" /\ ~stopped /\ phase' = "corrected" /\ Defect # "stuck"
           /\ UNCHANGED <<owners,approved,epoch,stopped>>
Retry == /\ (phase = "corrected" \/ (Defect = "retry" /\ phase = "failed"))
         /\ ~stopped /\ phase' = "ready" /\ UNCHANGED <<owners,stopped,approved,epoch>>
Verify == /\ phase = "running" /\ ~stopped /\ phase' = "verified"
          /\ owners' = {} /\ UNCHANGED <<stopped,approved,epoch>>
Approve == /\ phase = "verified" /\ ~stopped /\ ~approved /\ approved' = TRUE
           /\ UNCHANGED <<owners,phase,stopped,epoch>>
Finish == /\ (approved \/ Defect = "approval") /\ ~stopped /\ phase = "verified"
          /\ Defect # "stall" /\ phase' = "done"
          /\ UNCHANGED <<owners,stopped,epoch,approved>>
Next == Start \/ Stop \/ Resume \/ Crash \/ Reconcile \/ Correct \/ Retry \/ Verify \/ Approve \/ Finish
\* Strong fairness excludes an infinite sequence of crashes before verification.
Spec == Init /\ [][Next]_v /\ WF_v(Start) /\ SF_v(Verify) /\ WF_v(Reconcile)
        /\ WF_v(Correct) /\ WF_v(Retry) /\ WF_v(Finish)
Exclusive == Cardinality(owners) <= 1
Owned == (phase = "running" <=> owners # {})
Authorized == (phase = "done" => approved)
NoStart == [][stopped => epoch' = epoch]_v
NoReplay == [][phase = "unknown" => epoch' = epoch]_v
NoSkip == [][phase = "failed" => phase' # "ready"]_v
Progress == (<>[](~stopped)) => <>(phase = "verified")
Completion == (<>[](~stopped) /\ <>approved) => <>(phase = "done")
=========================================================================
