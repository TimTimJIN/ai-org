package autopilot

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestEditSchedule(t *testing.T) {
	a, b, c := "case-"+strings.Repeat("a", 32), "case-"+strings.Repeat("b", 32), "case-"+strings.Repeat("c", 32)
	two := `{"entries":[{"case":"` + a + `","project":"C:\\p","task":"x<y>","mode":"watch","rounds":4,"enabled":false},{"case":"` + b + `","project":"C:\\q"}]}`
	const dir = `C:\作業 1`
	for _, x := range []struct {
		name, raw, id, project, task, mode string
		rounds                             int
		order                              string // Case letters of the result, or "" if refused.
	}{
		{"first", noSchedule, a, dir, "", "auto", 1, "a"},
		{"last", two, c, dir, "作業", "unattended", 5, "abc"},
		{"replaced", two, a, dir, "", "auto", 1, "ba"},
		{"long-task", two, c, dir, strings.Repeat("あ", 4000), "auto", 1, "abc"},
		{"too-long-task", two, c, dir, strings.Repeat("あ", 4001), "auto", 1, ""},
		{"relative", two, c, `p\q`, "", "auto", 1, ""},
		{"no-project", two, c, "", "", "auto", 1, ""},
		{"mode", two, c, dir, "", "night", 1, ""},
		{"rounds-0", two, c, dir, "", "auto", 0, ""},
		{"rounds-6", two, c, dir, "", "auto", 6, ""},
		{"id", two, "case-1", dir, "", "auto", 1, ""},
		{"utf8-task", two, c, dir, "\xff", "auto", 1, ""},
		{"utf8-project", two, c, dir + "\xff", "", "auto", 1, ""},
		{"damaged", "{", c, dir, "", "auto", 1, ""},
		{"empty", "", c, dir, "", "auto", 1, ""},
		{"twice", strings.ReplaceAll(two, b, a), c, dir, "", "auto", 1, ""},
	} {
		got, e := AddEntry([]byte(x.raw), x.id, x.project, x.task, x.mode, x.rounds)
		all, _ := schedule(got)
		order := ""
		for _, e := range all {
			order += e.Case[5:6]
			if e.Case == a && x.id != a && (e.Enabled || *e.Task != "x<y>" || e.Mode != "watch" || e.Rounds != 4 || e.Project != `C:\p`) {
				t.Error(x.name, "other entry changed", e)
			}
		}
		if (e == nil) != (x.order != "") || order != x.order {
			t.Error(x.name, order, e)
			continue
		}
		if e == nil {
			if n := all[len(all)-1]; n.Project != x.project || n.Mode != x.mode || n.Rounds != x.rounds || !n.Enabled || (n.Task == nil) != (x.task == "") || n.Task != nil && *n.Task != x.task {
				t.Error(x.name, n)
			}
		}
	}
	got, e := RemoveEntry([]byte(two), a)
	if all, _ := schedule(got); e != nil || len(all) != 1 || all[0].Case != b || !all[0].Enabled {
		t.Error(string(got), e)
	}
	if got, e = RemoveEntry(got, b); e != nil || !strings.Contains(string(got), `"entries": []`) {
		t.Error(string(got), e)
	}
	if _, e = RemoveEntry(got, b); !errors.Is(e, ErrNothing) {
		t.Error(e)
	}
	if _, e = RemoveEntry([]byte("{"), a); e == nil || errors.Is(e, ErrNothing) {
		t.Error(e)
	}
}

func TestSaveSchedule(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	id := "case-" + strings.Repeat("a", 32)
	if RemoveSchedule(root, id) != ErrNothing || RemoveSchedule(nil, id) != ErrNothing || present(root, scheduleFile) {
		t.Fatal("removed from nothing")
	}
	if _, e = AddSchedule(root, id, `C:\p`, "", "auto", 1); e != nil {
		t.Fatal(e)
	}
	before, _ := root.ReadFile(scheduleFile)
	if _, e = AddSchedule(root, id, `C:\p`, "", "auto", 9); e == nil {
		t.Fatal("accepted")
	}
	write(t, root, scheduleFile+".committing", "")
	if RemoveSchedule(root, id) == nil {
		t.Fatal("ignored a competing change")
	}
	if after, _ := root.ReadFile(scheduleFile); string(after) != string(before) {
		t.Fatal("changed", string(after))
	}
	if root.Remove(scheduleFile+".committing") != nil || RemoveSchedule(root, id) != nil {
		t.Fatal("not removed")
	}
	write(t, root, scheduleFile, "{")
	if _, e = ShowSchedule(root); e == nil {
		t.Fatal("damaged file shown")
	}
}
