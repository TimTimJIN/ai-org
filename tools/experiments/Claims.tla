--------------------------- MODULE Claims ---------------------------
EXTENDS FiniteSets, Naturals
CONSTANT Defect
VARIABLES owners, phase, turn, expected
Agents == {"A", "B"}
vars == <<owners, phase, turn, expected>>
Init == /\ owners = {} /\ phase = "active" /\ turn = "A" /\ expected = "A"
Claim(a) == /\ phase = "active" \/ Defect = "pause"
            /\ owners = {} \/ Defect = "race"
            /\ owners' = owners \cup {a}
            /\ UNCHANGED <<phase, turn, expected>>
Stop == /\ phase = "active"
        /\ phase' = IF owners = {} THEN "held" ELSE "pending"
        /\ UNCHANGED <<owners, turn, expected>>
Ack == /\ phase = "pending"
       /\ phase' = "held"
       /\ UNCHANGED <<owners, turn, expected>>
Resume == /\ phase = "held"
          /\ phase' = "active"
          /\ UNCHANGED <<owners, turn, expected>>
Release(done) == /\ owners # {} /\ phase # "pending"
                 /\ owners' = {}
                 /\ expected' = IF done /\ owners = {expected}
                                 THEN CHOOSE a \in Agents: a # expected
                                 ELSE expected
                 /\ turn' = IF (done \/ Defect = "early") /\ turn \in owners
                            THEN IF turn = "A" THEN "B" ELSE "A" ELSE turn
                 /\ UNCHANGED phase
Next == \/ \E a \in Agents: Claim(a)
        \/ Stop \/ Ack \/ Resume \/ Release(TRUE) \/ Release(FALSE)
Rotation == turn = expected
Exclusive == Cardinality(owners) <= 1
NoNew == [][(phase # "active") => (owners' \subseteq owners)]_vars
====================================================================
