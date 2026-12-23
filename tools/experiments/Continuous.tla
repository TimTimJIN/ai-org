--------------------------- MODULE Continuous ---------------------------
EXTENDS Naturals, FiniteSets
VARIABLES owners, stopped, phase, approved, runs
v == <<owners, stopped, phase, approved, runs>>
Init == /\ owners = {} /\ stopped = FALSE /\ phase = "ready"
        /\ approved = FALSE /\ runs = 0
Start == /\ phase = "ready" /\ ~stopped /\ owners = {}
         /\ \E a \in {"old","new"} : owners' = {a}
         /\ phase' = "running" /\ runs' = runs+1
         /\ UNCHANGED <<approved,stopped>>
Stop == /\ ~stopped /\ stopped' = TRUE /\ UNCHANGED <<phase,approved,runs,owners>>
Resume == /\ stopped /\ stopped' = FALSE /\ UNCHANGED <<phase,approved,runs,owners>>
Crash == /\ phase = "running" /\ phase' = "unknown" /\ owners' = {}
         /\ UNCHANGED <<stopped,approved,runs>>
Reconcile == /\ phase = "unknown" /\ ~stopped
             /\ phase' \in {"verified","failed"}
             /\ UNCHANGED <<owners,approved,runs,stopped>>
Retry == /\ phase = "failed" /\ runs < 2 /\ ~stopped
         /\ phase' = "ready" /\ UNCHANGED <<owners,stopped,approved,runs>>
Verify == /\ phase = "running" /\ ~stopped /\ phase' = "verified"
          /\ owners' = {} /\ UNCHANGED <<stopped,approved,runs>>
Approve == /\ phase = "verified" /\ ~stopped /\ ~approved /\ approved' = TRUE
           /\ UNCHANGED <<owners,phase,stopped,runs>>
Finish == /\ approved /\ ~stopped /\ phase = "verified" /\ phase' = "done"
          /\ UNCHANGED <<owners,stopped,runs,approved>>
Next == Start \/ Stop \/ Resume \/ Crash \/ Reconcile \/ Retry \/ Verify \/ Approve \/ Finish
Spec == Init /\ [][Next]_v /\ WF_v(Start) /\ WF_v(Verify) /\ WF_v(Reconcile) /\ WF_v(Retry) /\ WF_v(Finish)
Safe == /\ Cardinality(owners) <= 1
        /\ (phase = "running" <=> owners # {})
        /\ (phase = "done" => approved)
        /\ runs <= 2
NoStart == [][stopped => runs' = runs]_v
Progress == (<>[](~stopped)) => <>(phase = "verified" \/ (phase = "failed" /\ runs = 2))
Completion == (<>[](~stopped) /\ <>approved) => <>(phase = "done")
=========================================================================
