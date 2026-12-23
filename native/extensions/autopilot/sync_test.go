package autopilot

import (
	"strings"
	"testing"
)

func TestSyncHistory(t *testing.T) {
	u := Update{"item", "case-" + strings.Repeat("a", 32), strings.Repeat("b", 32), "first", 1}
	v := u
	v.Revision = 2
	v.Note = "second"
	list := []Update{v, u}
	o := Observation{u.ID, u.Case, u.Page, "進行中", u.Case + "\n"}
	check := func(want string, rev string) {
		t.Helper()
		p, err := PlanHistory(list, []Observation{o})
		if err != nil || len(p) != 1 || p[0].Action != want || !strings.HasSuffix(p[0].Marker, rev) {
			t.Fatal(want, p, err)
		}
	}
	check("append", "r1")
	a := "## ai-org-sync-item-r1\n\nfirst\n"
	b := "## ai-org-sync-item-r2\n\nsecond\n"
	o.Body += a
	check("append", "r2")
	o.Body += b
	check("ack", "r2")
	o.Status = "保留"
	check("inspect", "r2")
	o.Status = "進行中"
	for _, body := range []string{b, b + a, a + a + b, a + b + b, strings.Replace(a, "first", "edited", 1) + b, a + b + "## ai-org-sync-item-r3\n\nthird"} {
		o.Body = u.Case + "\n" + body
		check("inspect", "r2")
	}
	if p, e := PlanHistory(list, nil); e != nil || p[0].Action != "refetch" {
		t.Fatal(p, e)
	}
	for _, bad := range [][]Update{{v}, {u, u}, {u, {u.ID, u.Case, strings.Repeat("c", 32), "x", 2}}} {
		if _, err := PlanHistory(bad, nil); err == nil {
			t.Fatal("invalid local history")
		}
	}
}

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
