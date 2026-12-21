--------------------------- MODULE Claims ---------------------------
EXTENDS FiniteSets, Naturals
CONSTANT Defect
VARIABLES owners, phase, turn
Agents == {"A", "B"}
vars == <<owners, phase, turn>>
Init == /\ owners = {} /\ phase = "active" /\ turn = "A"
Claim(a) == /\ phase = "active" \/ Defect = "pause"
            /\ owners = {} \/ Defect = "race"
            /\ owners' = owners \cup {a}
            /\ UNCHANGED <<phase, turn>>
Stop == /\ phase = "active"
        /\ phase' = IF owners = {} THEN "held" ELSE "pending"
        /\ UNCHANGED <<owners, turn>>
Ack == /\ phase = "pending"
       /\ phase' = "held"
       /\ UNCHANGED <<owners, turn>>
Resume == /\ phase = "held"
          /\ phase' = "active"
          /\ UNCHANGED <<owners, turn>>
Release(done) == /\ owners # {} /\ phase # "pending"
                 /\ owners' = {}
                 /\ turn' = IF (done) /\ turn \in owners
                            THEN IF turn = "A" THEN "B" ELSE "A" ELSE turn
                 /\ UNCHANGED phase
Next == \/ \E a \in Agents: Claim(a)
        \/ Stop \/ Ack \/ Resume \/ Release(TRUE) \/ Release(FALSE)
Exclusive == Cardinality(owners) <= 1
NoNew == [][(phase # "active") => (owners' \subseteq owners)]_vars
====================================================================
