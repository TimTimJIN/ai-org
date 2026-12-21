"""Replay a shortest path to each abstract state against real isolated cases."""
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from case_editing import CaseEditing
from workspace_hub import CaseStore

AGENTS = ("Codex", "Claude Code")
ACTIONS = (*AGENTS, "stop", "ack", "resume", "release", "complete")
INITIAL = (None, "active", "Codex")


def transition(state, action):
    owner, phase, turn = state
    if action in AGENTS and owner is None and phase == "active":
        return action, phase, turn
    if action == "stop" and phase == "active":
        return owner, "pending" if owner else "held", turn
    if action == "ack" and phase == "pending":
        return owner, "held", turn
    if action == "resume" and phase == "held":
        return owner, "active", turn
    if action in ("release", "complete") and owner and phase != "pending":
        if action == "complete" and owner == turn:
            turn = AGENTS[1 - AGENTS.index(turn)]
        return None, phase, turn
    return None


def paths():
    found = {INITIAL: ()}
    queue = [INITIAL]
    for state in queue:
        for action in ACTIONS:
            target = transition(state, action)
            if target and target not in found:
                found[target] = (*found[state], action)
                queue.append(target)
    return found


class ClaimModelTests(unittest.TestCase):
    def test_transitions(self):
        states = paths()
        self.assertEqual(len(states), 16)
        with TemporaryDirectory() as tmp:
            store = CaseStore(Path(tmp) / "cases")
            for state, path in states.items():
                for action in ACTIONS:
                    with self.subTest(state=state, action=action):
                        self.replay(store, path, state, action)

    def replay(self, store, path, state, action):
        case = store.create("Model", "Replay", plan="codex-implements", alternate=True)["id"]
        editing = CaseEditing(store, case)
        token = "invalid"
        request = "invalid"

        def step(op):
            nonlocal token, request
            if op in AGENTS:
                token = editing.acquire(op)
            elif op == "stop":
                request = editing.request_pause()["request_id"]
            elif op == "ack":
                editing.acknowledge_pause(token, request)
            elif op == "resume":
                editing.resume(request, "")
            else:
                editing.release(token, complete_turn=op == "complete")

        def observe():
            phase = editing.control_view()["phase"]
            if phase in ("acknowledged", "unassigned"):
                phase = "held"
            plan = store.roles(case)
            self.assertFalse(plan["warning"])
            turn = AGENTS[0] if plan["plan"] == "codex-implements" else AGENTS[1]
            return (editing.current() or {}).get("agent"), phase, turn

        for op in path:
            step(op)
        self.assertEqual(observe(), state)
        expected = transition(state, action)
        if expected is None:
            with self.assertRaises(ValueError):
                step(action)
        else:
            step(action)
        self.assertEqual(observe(), expected or state)
