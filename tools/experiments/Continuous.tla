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
         /\ phase' = "reserved" /\ epoch' = ~epoch
         /\ UNCHANGED <<approved,stopped>>
Stop == /\ ~stopped /\ stopped' = TRUE /\ UNCHANGED <<phase,approved,epoch,owners>>
\* Only the user can resume or approve. Neither action is assumed fair.
Resume == /\ stopped /\ stopped' = FALSE /\ UNCHANGED <<phase,approved,epoch,owners>>
Busy == {"reserved","startOne","startBoth","running","endOne","endBoth"}
\* A single write can survive a crash. Only a reconciled pair permits progress.
Move(src,dst) == /\ phase = src /\ phase' = dst
                 /\ UNCHANGED <<stopped,approved,epoch,owners>>
FirstStart == ~stopped /\ Move("reserved","startOne")
SecondStart == ~stopped /\ Move("startOne","startBoth")
RecordStart == FirstStart \/ SecondStart
Dispatch == /\ (~stopped \/ Defect = "late")
            /\ (Move("startBoth","running") \/ (Defect = "singleStart" /\ Move("startOne","running")))
\* Recording a result may continue after STOP. The cursor cannot advance.
FirstEnd == Move("running","endOne")
SecondEnd == Move("endOne","endBoth")
RecordEnd == FirstEnd \/ SecondEnd
Crash == /\ phase \in Busy /\ owners' = {}
         /\ phase' = IF phase \in {"reserved","startOne","startBoth"} THEN "unsent" ELSE "unknown"
         /\ UNCHANGED <<stopped,approved,epoch>>
Reconcile == /\ phase \in {"unknown","unsent"} /\ ~stopped
             /\ (  /\ phase' = "failed" /\ owners' = {}
                  \/ /\ (phase = "unknown" \/ Defect = "fabricated")
                     /\ phase' = "endBoth" /\ owners' = {"new"})
             /\ UNCHANGED <<approved,epoch,stopped>>
Correct == /\ phase = "failed" /\ ~stopped /\ phase' = "corrected" /\ Defect # "stuck"
           /\ UNCHANGED <<owners,approved,epoch,stopped>>
Retry == /\ (phase = "corrected" \/ (Defect = "retry" /\ phase = "failed"))
         /\ ~stopped /\ phase' = "ready" /\ UNCHANGED <<owners,stopped,approved,epoch>>
Verify == /\ (phase = "endBoth" \/ (Defect = "singleEnd" /\ phase = "endOne")) /\ ~stopped /\ phase' = "verified"
          /\ owners' = {} /\ UNCHANGED <<stopped,approved,epoch>>
Approve == /\ phase = "verified" /\ ~stopped /\ ~approved /\ approved' = TRUE
           /\ UNCHANGED <<owners,phase,stopped,epoch>>
Finish == /\ (approved \/ Defect = "approval") /\ ~stopped /\ phase = "verified"
          /\ Defect # "stall" /\ phase' = "done"
          /\ UNCHANGED <<owners,stopped,epoch,approved>>
Next == RecordStart \/ Dispatch \/ RecordEnd \/ Start \/ Stop \/ Resume \/ Crash \/ Reconcile \/ Correct \/ Retry \/ Verify \/ Approve \/ Finish
\* Strong fairness excludes an infinite sequence of crashes before verification.
Spec == Init /\ [][Next]_v /\ WF_v(Start) /\ SF_v(Verify)
        /\ SF_v(RecordStart) /\ SF_v(Dispatch) /\ SF_v(FirstEnd) /\ SF_v(SecondEnd)
        /\ (Defect = "unfair" \/ SF_v(SecondStart)) /\ WF_v(Reconcile)
        /\ WF_v(Correct) /\ WF_v(Retry) /\ WF_v(Finish)
Exclusive == Cardinality(owners) <= 1
PairedStart == [][phase' = "running" => phase \in {"startBoth","running"}]_v
PairedEnd == [][phase' = "verified" => phase \in {"endBoth","verified"}]_v
Paused == [][stopped /\ phase # "running" => phase' # "running"]_v
Owned == (phase \in Busy <=> owners # {})
Authorized == (phase = "done" => approved)
NoStart == [][stopped => epoch' = epoch]_v
NoPhantom == [][phase = "unsent" => phase' # "endBoth"]_v
NoReplay == [][(phase \in {"unknown","unsent"}) => epoch' = epoch]_v
NoSkip == [][phase = "failed" => phase' # "ready"]_v
Progress == (<>[](~stopped)) => <>(phase = "verified")
Completion == (<>[](~stopped) /\ <>approved) => <>(phase = "done")
=========================================================================
