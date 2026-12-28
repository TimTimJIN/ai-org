package editing

import (
	"ai-org/native/internal/casestore"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestSetPlan(t *testing.T) {
	m, base := fixture(t)
	drop(base, rolesFile)
	path := recordPath(base, rolesFile)
	revision := func() string {
		t.Helper()
		p, e := m.Plan()
		if e != nil {
			t.Fatal(e)
		}
		return p.Revision
	}
	if e := m.SetPlan("Gemini", false, revision()); e == nil {
		t.Fatal("unknown implementer")
	}
	if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("written", e)
	}
	// The same fields as CaseStore.role_record.
	for _, x := range []struct {
		implementer, plan, reviewer string
		alternate                   bool
	}{{"Codex", "codex-implements", "Claude Code", false}, {"Claude Code", "claude-implements", "Codex", true}} {
		old := revision()
		if e := m.SetPlan(x.implementer, x.alternate, old); e != nil {
			t.Fatal(e)
		}
		r := readJSON(t, path)
		if r["case_id"] != testID || r["plan"] != x.plan || r["implementer"] != x.implementer || r["reviewer"] != x.reviewer ||
			r["alternate"] != x.alternate || r["schema_version"] != 1.0 || r["updated_at"] == "" || len(r) != 8 ||
			strings.Contains(r["note"].(string), "交互") != x.alternate {
			t.Fatal(r)
		}
		before, _ := os.ReadFile(path)
		if e := m.SetPlan("Codex", false, old); !errors.Is(e, ErrPlanChanged) {
			t.Fatal("stale", e)
		}
		if after, _ := os.ReadFile(path); string(after) != string(before) {
			t.Fatal("stale choice written")
		}
	}
	// The claim that already swapped the plan stays recorded.
	good, _ := os.ReadFile(path)
	put(t, base, rolesFile, with(strings.TrimSpace(string(good)), `"`+turnClaimKey+`":"c9"`))
	if e := m.SetPlan("Codex", true, revision()); e != nil {
		t.Fatal(e)
	}
	if r := readJSON(t, path); r[turnClaimKey] != "c9" || r["plan"] != "codex-implements" {
		t.Fatal(r)
	}
	// While another AI holds the gate, nothing is written.
	other, e := casestore.Open(base, testID)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	now := revision()
	if e := other.WithLock(func() error { return m.SetPlan("Claude Code", false, now) }); !errors.Is(e, casestore.ErrBusy) {
		t.Fatal("gate", e)
	}
	if revision() != now {
		t.Fatal("written without the gate")
	}
}
