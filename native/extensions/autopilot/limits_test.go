package autopilot

import (
	"os"
	"strings"
	"testing"
)

func TestEditLimits(t *testing.T) {
	w := func(s ...string) (out [][3]string) {
		out = [][3]string{}
		for i := 0; i < len(s); i += 3 {
			out = append(out, [3]string{s[i], s[i+1], s[i+2]})
		}
		return
	}
	for _, x := range []struct {
		name, raw string
		changes   map[string]int
		windows   [][3]string
		want      string // A part of the result, or "" if refused.
	}{
		{"default", "", map[string]int{"run_minutes": 90}, nil, `"run_minutes": 90`},
		{"keeps-window", "{}", map[string]int{"max_reviews": 10}, nil, `"start": "23:00"`},
		{"keeps-others", `{"turn_minutes":7}`, map[string]int{"max_runs_per_day": 0}, nil, `"turn_minutes": 7`},
		{"window", `{"max_reviews":9}`, nil, w("09:00", "10:30", "watch"), `"end": "10:30"`},
		{"clear", "", nil, w(), `"windows": []`},
		{"nothing", "", nil, nil, ""},
		{"unknown", "", map[string]int{"budget": 1}, nil, ""},
		{"low", "", map[string]int{"run_minutes": 4}, nil, ""},
		{"high", "", map[string]int{"max_minutes_per_day": 1441}, nil, ""},
		{"negative", "", map[string]int{"max_runs_per_day": -1}, nil, ""},
		{"same-ends", "", nil, w("09:00", "09:00", "watch"), ""},
		{"bad-time", "", nil, w("24:00", "09:00", "watch"), ""},
		{"bad-mode", "", nil, w("08:00", "09:00", "auto"), ""},
		{"too-many", "", nil, w(strings.Split(strings.Repeat("08:00,09:00,watch,", 13), ",")[:39]...), ""},
		{"damaged", "{", map[string]int{"run_minutes": 90}, nil, ""},
		{"invalid-present", `{"run_minutes":1}`, map[string]int{"run_minutes": 90}, nil, ""},
		{"unknown-present", `{"other":1}`, map[string]int{"run_minutes": 90}, nil, ""},
		{"duplicate", `{"run_minutes":60,"run_minutes":60}`, map[string]int{"run_minutes": 90}, nil, ""},
	} {
		got, e := EditLimits([]byte(x.raw), x.changes, x.windows)
		if (e == nil) != (x.want != "") || !strings.Contains(string(got), x.want) {
			t.Error(x.name, string(got), e)
		}
	}
}

func TestSetLimits(t *testing.T) {
	for _, mode := range []string{"new", "existing", "empty", "damaged", "busy", "refused"} {
		root, e := os.OpenRoot(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		before, minutes := "", 90
		switch mode {
		case "existing", "busy", "refused":
			before = `{"max_reviews":5}`
		case "damaged":
			before = "{"
		}
		if mode != "new" && root.WriteFile(limitsFile, []byte(before), 0600) != nil {
			t.Fatal("fixture")
		}
		if mode == "busy" && root.WriteFile(limitsFile+".committing", nil, 0600) != nil {
			t.Fatal("fixture")
		}
		if mode == "refused" {
			minutes = 1
		}
		data, e := SetLimits(root, map[string]int{"run_minutes": minutes}, nil)
		now, _ := read(root, limitsFile, "")
		if ok := mode == "new" || mode == "existing"; ok != (e == nil) || ok && string(now) != string(data) || !ok && string(now) != before {
			t.Error(mode, e, string(now))
		}
		shown, e := ShowLimits(root)
		if mode == "existing" && (e != nil || string(shown) != string(data) || !strings.Contains(string(shown), `"max_reviews": 5`)) {
			t.Error(mode, string(shown), e)
		}
		if (mode == "empty" || mode == "damaged") && e == nil {
			t.Error("shown", mode)
		}
		if mode != "busy" && present(root, limitsFile+".committing") {
			t.Error("staging left", mode)
		}
		root.Close()
	}
	if data, e := ShowLimits(nil); e != nil || !strings.Contains(string(data), `"max_runs_per_day": 6`) {
		t.Error(string(data), e)
	}
}

func TestReplaceFileChanged(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if replaceFile(root, "x", []byte("new"), func() bool { return false }) == nil || present(root, "x") || present(root, "x.committing") {
		t.Fatal("published after a failed recheck")
	}
}
