package autopilot

import (
	"strings"
	"testing"
)

func TestChangeSequence(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	s := ReleaseState{Project: "sample", Installed: a, Accepted: a, Remote: a}
	if _, e := s.Propose("switch", b); e == nil {
		t.Fatal("not reflected")
	}
	for _, step := range []struct{ op, to string }{{"push", b}, {"switch", b}, {"accept", b}, {"rollback", a}, {"accept", a}} {
		req, e := s.Propose(step.op, step.to)
		if e != nil {
			t.Fatal(step, e)
		}
		deny := func(state ReleaseState, c *Change, verified bool) {
			t.Helper()
			if got, e := state.Rehearse(req, c, verified); e == nil || got != state {
				t.Fatal("changed", step)
			}
		}
		deny(s, nil, true)
		moved := s
		moved.Remote = strings.Repeat("c", 40)
		deny(moved, &req, true)
		deny(s, &req, false)
		wrong := req
		wrong.Project = "other"
		deny(s, &wrong, true)
		wrong = req
		wrong.Action = "other"
		deny(s, &wrong, true)
		held := s
		held.Held = true
		deny(held, &req, true)
		s, e = s.Rehearse(req, &req, true)
		if e != nil {
			t.Fatal(step, e)
		}
		deny(s, &req, true)
		if (step.op == "switch" || step.op == "rollback") && s.Accepted != "" {
			t.Fatal("implicit acceptance")
		}
	}
	if s.Installed != a || s.Remote != b || s.Accepted != a || s.Generation != 5 {
		t.Fatal(s)
	}
}
