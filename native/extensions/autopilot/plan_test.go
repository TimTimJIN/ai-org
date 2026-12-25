package autopilot

import (
	"os"
	"strings"
	"testing"
	"time"
)

const a = "case-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const b = "case-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestNight(t *testing.T) {
	l, e := parseLimits([]byte("{}"))
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 1440; i++ {
		at := time.Date(2026, 12, 22, i/60, i%60, 0, 0, time.Local)
		if (l.mode(at) == "unattended") != (i < 420 || i >= 1380) {
			t.Fatal(at)
		}
	}
	for _, bad := range []string{`{"windows":[{"start":"07:00","end":"07:00","mode":"watch"}]}`, `{"windows":[{"start":"23:10"}]}`, `{"run_minutes":null}`, `{"turn_minutes":true}`, `{"max_runs_per_day":49}`, `{"max_minutes_per_day":-1}`} {
		if _, err := parseLimits([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
func TestPreview(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	write := func(name, data string) {
		if err := root.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 22, 23, 0, 0, 0, time.Local)
	preview := func() Decision {
		d, e := Preview(root, at, func(id, path string) bool { return true })
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	for _, name := range []string{"runs", "holds"} {
		if err := root.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := `{"entries":[{"case":"` + a + `","project":"a","mode":"watch"},{"case":"` + b + `","project":"b"}]}`
	write("schedule.json", config)
	if d := preview(); d.Case != a || d.Mode != "watch" {
		t.Fatal(d)
	}
	log := "runs/2026-12-22.jsonl"
	start := `{"event":"start","day":"2026-12-22","case":"` + a + `","run_id":"1"}`
	end := `{"event":"end","day":"2026-12-22","case":"` + a + `","run_id":"1","minutes":15}`
	release := `{"event":"release_hold","day":"2026-12-22","case":"` + a + `"}`
	write(log, start)
	write("limits.json", `{"max_minutes_per_day":65}`)
	if d := preview(); d.Case != b || d.Minutes != 5 || d.Mode != "unattended" {
		t.Fatal(d)
	}
	write(log, start+"\n"+end+"\n"+release)
	write("holds/"+b+".json", "{}")
	if d := preview(); d.Case != a || d.Minutes != 50 {
		t.Fatal(d)
	}
	write("limits.json", `{"max_runs_per_case_per_day":1}`)
	if d := preview(); d.Why != "no_candidate" {
		t.Fatal(d)
	}
	write("limits.json", `{"max_runs_per_day":1}`)
	if d := preview(); d.Why != "limit" {
		t.Fatal(d)
	}
	at = at.Add(time.Hour)
	if d := preview(); d.Case != a || d.Minutes != 60 {
		t.Fatal(d)
	}
	write("schedule.json", strings.Replace(config, b, a, 1))
	if _, e := Preview(root, at, nil); e == nil {
		t.Fatal("duplicate")
	}
	write("LOCK", "")
	if d := preview(); d.Why != "lock" {
		t.Fatal(d)
	}
	write("STOP", "")
	if d := preview(); d.Why != "stop" {
		t.Fatal(d)
	}
}

func TestPreviewBound(t *testing.T) {
	at := time.Date(2026, 12, 22, 23, 0, 0, 0, time.Local)
	for _, name := range []string{"unchanged", "outside", "next-day", "limits.json", "schedule.json", "runs/2026-12-22.jsonl", "unreadable"} {
		t.Run(name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			write := func(path, data string) {
				t.Helper()
				if err := root.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := root.Mkdir("runs", 0700); err != nil {
				t.Fatal(err)
			}
			initial := `{"entries":[{"case":"` + a + `","project":"a"}]}`
			write("schedule.json", initial)
			now := at.Add(time.Minute)
			d, verify, err := PreviewBound(root, at, func(id, project string) bool {
				switch name {
				case "outside":
					now = at.Add(-time.Minute)
				case "next-day":
					now = at.Add(time.Hour)
				case "limits.json":
					write(name, `{"max_runs_per_day":1}`)
				case "schedule.json":
					write(name, `{"entries":[{"case":"`+a+`","project":"b"}]}`)
				case "runs/2026-12-22.jsonl":
					write(name, `{"event":"start","case":"`+a+`","run_id":"1","day":"2026-12-22"}`+"\n")
				case "unreadable":
					if e := root.Mkdir("limits.json", 0700); e != nil {
						t.Fatal(e)
					}
				}
				return true
			})
			if err != nil || d.Action != "would_run" || verify == nil {
				t.Fatal(d, err)
			}
			if got := verify(now); name == "unchanged" && got != nil || name != "unchanged" && got != ErrBlocked {
				t.Fatal(got)
			}
		})
	}
}

func TestPreviewControlChange(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = root.WriteFile("schedule.json", []byte(`{"entries":[{"case":"`+a+`","project":"a"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 22, 23, 0, 0, 0, time.Local)
	d, err := Preview(root, at, func(id, dir string) bool {
		if e := root.WriteFile("STOP", nil, 0600); e != nil {
			t.Fatal(e)
		}
		return true
	})
	if err != nil || d.Action != "none" {
		t.Fatal(d, err)
	}
	if err = root.Remove("STOP"); err != nil {
		t.Fatal(err)
	}
	if d, err = Preview(root, at, nil); err != nil || d.Action != "none" {
		t.Fatal(d, err)
	}
}
