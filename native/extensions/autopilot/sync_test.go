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

func TestSyncCaseField(t *testing.T) {
	id := "case-" + strings.Repeat("1", 32)
	for _, s := range []string{id + "\n", "管理<br />" + id + "<br />親案件 x"} {
		if !mentionsCase(s, id) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{id + "x", "x" + id, id + "\n" + id, "## ai-org-sync-task-r1\n\n" + id, "親案件 " + id, id + "\ncase-" + strings.Repeat("a", 32)} {
		if mentionsCase(s, id) {
			t.Fatal(s)
		}
	}
}

func TestChildHistory(t *testing.T) {
	u := Update{"item", "case-" + strings.Repeat("a", 32), strings.Repeat("b", 32), "first", 1}
	v := u
	v.Note = "second"
	v.Revision = 2
	o := Observation{u.ID, u.Case, u.Page, "進行中", u.Case + "\n## ai-org-sync-item-r1\n\nfirst\n## ai-org-sync-item-r2\n\nsecond\n"}
	check := func(action string, c ...ChildStatus) {
		t.Helper()
		plans, e := AuditHistory([]Update{v, u}, []Observation{o}, c)
		if action == "invalid" {
			if e == nil {
				t.Fatal(plans)
			}
			return
		}
		if e != nil || len(plans) != 1 || plans[0].Action != action {
			t.Fatal(plans, e)
		}
	}
	check("read_child")
	c := ChildStatus{"item", u.Case, "ai-org-sync-item-r2", strings.Repeat("a", 64), strings.Repeat("A", 64)}
	check("ack", c)
	check("invalid", c, c)
	c.Marker = "ai-org-sync-item-r1"
	check("refresh_child", c)
	c.CurrentHash = strings.Repeat("c", 64)
	check("inspect", c)
	c.CurrentHash = c.Hash
	c.Marker = "ai-org-sync-item-r3"
	check("inspect", c)
	c.Marker = "ai-org-sync-item-r2"
	c.Case = "wrong"
	check("inspect", c)
	c.ID = "other"
	check("invalid", c)
}

func TestScopedCompletion(t *testing.T) {
	u := Update{"sample", "case-" + strings.Repeat("1", 32), strings.Repeat("2", 32), "検証範囲内で完了。合成試験。", 1}
	marker := "ai-org-sync-sample-r1"
	c := ChildStatus{u.ID, u.Case, marker, strings.Repeat("a", 64), strings.Repeat("A", 64)}
	o := Observation{u.ID, u.Case, u.Page, "完了", u.Case + "\n## " + marker + "\n\n" + u.Note + "\n"}
	check := func(want string, child ...ChildStatus) {
		t.Helper()
		obs := []Observation{o}
		p, e := AuditHistory([]Update{u}, obs, child)
		if e != nil || len(p) != 1 || p[0].Action != want || obs[0] != o {
			t.Fatal(e, p)
		}
	}
	check("ack", c)
	check("inspect")
	bad := c
	bad.CurrentHash = strings.Repeat("b", 64)
	check("inspect", bad)
	o.Status = "待ち"
	check("inspect", c)
	o.Status = "完了"
	o.Body = u.Case
	check("inspect", c)
	u.Note = "検証範囲内で完了。"
	o.Body = u.Case + "\n## " + marker + "\n\n" + u.Note + "\n"
	check("inspect", c)
	o.Body = u.Case
	u.Note = "unscoped"
	o.Body += "\n## " + marker + "\n\n" + u.Note + "\n"
	check("inspect", c)
}
