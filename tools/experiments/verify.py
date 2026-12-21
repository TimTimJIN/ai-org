"""Optional symbolic checks. Run separately with z3-solver installed."""
from z3 import And, Bools, If, Not, Or, Solver, sat, unsat

active, busy, same, done, alternate, implementer = Bools(
    "active busy same done alternate implementer")
decision = If(Not(active), 0, If(Not(busy), 1, If(same, 2, 0)))
acquire = And(active, Not(busy))
resume = And(active, busy, same)
rotate = And(done, alternate, implementer)


def check(label, bad, expected):
    solver = Solver()
    solver.add(bad)
    result = solver.check()
    if result != expected:
        raise RuntimeError((label, result))
    print(label, result, solver.model() if result == sat else "")


check("decision contract", Or((decision == 1) != acquire, (decision == 2) != resume,
                              (decision == 0) != Not(Or(acquire, resume))), unsat)
check("stopped", And(Not(active), decision != 0), unsat)
check("foreign token", And(busy, Not(same), decision != 0), unsat)
check("unfinished rotation", And(Not(done), rotate), unsat)
check("mutant: ignore pause", And(Not(active), Not(busy), decision == 0), sat)
check("mutant: ignore done", And(alternate, implementer, Not(rotate)), sat)
