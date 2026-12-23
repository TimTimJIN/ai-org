package autopilot

import (
	"strings"
	"testing"
)

func TestPlanSync(t *testing.T) {
	u := Update{"P1-84", "case-" + strings.Repeat("1", 32), strings.Repeat("2", 32), "合成結果", 1}
	o := Observation{u.ID, u.Case, u.Page, "未着手", u.Case + "\n"}
	check := func(want string, list ...Observation) string {
		t.Helper()
		p, e := PlanSync([]Update{u}, list)
		if e != nil || len(p) != 1 || p[0].Action != want {
			t.Fatal(want, p, e)
		}
		return p[0].Marker
	}
	check("refetch")
	marker := check("start", o)
	o.Status = "待ち"
	check("inspect", o)
	o.Status = "進行中"
	check("append", o)
	o.Body += "## " + marker + "\n\n" + u.Note + "\n"
	check("ack", o)
	o.Body += "## " + marker
	check("inspect", o)
	if _, e := PlanSync([]Update{u}, []Observation{o, o}); e == nil {
		t.Fatal("duplicate")
	}
	o.Case = "wrong"
	check("inspect", o)
}
