package autopilot

import (
	"bytes"
	"os"
	"testing"
)

func TestMirrorStart(t *testing.T) {
	for _, kind := range []string{"ok", "case conflict", "guard", "changed", "linked", "stop", "duplicate", "truncated", "invalid", "daily guard"} {
		t.Run(kind, func(t *testing.T) {
			root, e := os.OpenRoot(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			cases, e := os.OpenRoot(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			defer cases.Close()
			if e = cases.Mkdir(a, 0700); e != nil {
				t.Fatal(e)
			}
			put := func(r *os.Root, path string, b []byte) {
				if err := r.WriteFile(path, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			const daily = "day.jsonl"
			path := a + "/" + caseJournal
			old := []byte("earlier\n")
			row := []byte(`{"case":"` + a + `","event":"start","run_id":"new"}` + "\n")
			before := []byte(`{"case":"` + a + `","event":"release_hold"}` + "\r\n")
			switch kind {
			case "guard":
				put(cases, path+".starting", []byte("busy"))
			case "daily guard":
				put(root, daily+".starting", []byte("busy"))
			case "duplicate":
				before = bytes.Clone(row)
			case "case conflict":
				before = bytes.Replace(before, []byte(a), []byte(b), 1)
			case "truncated":
				before = bytes.TrimSpace(before)
			case "invalid":
				before = []byte("invalid\n")
			}
			put(root, daily, old)
			put(cases, path, before)
			if kind == "linked" {
				if e = cases.Link(path, "other"); e != nil {
					t.Fatal(e)
				}
			}
			start := func() error {
				return appendBoth(root, cases, a, "new", daily, old, row, nil, func() bool {
					if kind == "changed" {
						before = bytes.Replace(before, []byte("hold"), []byte("test"), 1)
						put(cases, path, before)
					}
					return kind != "stop"
				})
			}
			err := start()
			if kind == "ok" {
				if err != nil {
					t.Fatal(err)
				}
				old = append(old, row...)
				before = append(before, row...)
				if start() == nil {
					t.Fatal("duplicate accepted")
				}
			} else if err == nil {
				t.Fatal("unexpected acceptance")
			}
			if data, err := cases.ReadFile(path); err != nil || !bytes.Equal(before, data) {
				t.Fatal("case", err)
			}
			if data, err := root.ReadFile(daily); err != nil || !bytes.Equal(old, data) {
				t.Fatal("daily", err)
			}
		})
	}
}

func TestEndPending(t *testing.T) {
	for _, kind := range []string{"held", "owner", "wrong step", "missing mirror", "different mirror", "duplicate start", "not held", "wrong run", "partial row"} {
		t.Run(kind, func(t *testing.T) {
			root, e := os.OpenRoot(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			cases, e := os.OpenRoot(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			defer cases.Close()
			if e = root.Mkdir("runs", 0700); e != nil {
				t.Fatal(e)
			}
			if e = cases.Mkdir(a, 0700); e != nil {
				t.Fatal(e)
			}
			put := func(r *os.Root, name string, data []byte) {
				if err := r.WriteFile(name, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			const daily = "runs/2026-12-23.jsonl"
			path := a + "/" + caseJournal
			common := `{"case":"` + a + `","day":"2026-12-23","run_id":"w","step":"one","mode":"unattended",`
			start := []byte(common + `"event":"start"}` + "\n")
			mirror := bytes.Clone(start)
			end := []byte(common + `"event":"end","kind":"interrupted","at":"2026-12-24T00:00:02","hold":true,"minutes":0}`)
			pid := 4
			switch kind {
			case "owner":
				pid++
			case "wrong step":
				end = bytes.Replace(end, []byte("one"), []byte("two"), 1)
			case "missing mirror":
				mirror = nil
			case "different mirror":
				mirror = bytes.Replace(mirror, []byte("one"), []byte("two"), 1)
			case "duplicate start":
				start = append(start, start...)
			case "not held":
				end = bytes.Replace(end, []byte("true"), []byte("false"), 1)
			case "wrong run":
				end = bytes.Replace(end, []byte(`"w"`), []byte(`"v"`), 1)
			case "partial row":
				start = bytes.TrimSpace(start)
			}
			put(root, daily, start)
			put(cases, path, mirror)
			put(root, "LOCK", []byte(`{"case":"`+a+`","day":"2026-12-23","run_id":"w","pid":4}`))
			put(root, "STOP", nil)
			finish := func() error { return EndPending(root, cases, a, "w", pid, end) }
			err := finish()
			if kind == "held" {
				if err != nil {
					t.Fatal(err)
				}
				start = append(append(start, end...), '\n')
				mirror = bytes.Clone(start)
				if finish() == nil {
					t.Fatal("replay")
				}
			} else if err == nil {
				t.Fatal("unexpected acceptance")
			}
			if data, err := cases.ReadFile(path); err != nil || !bytes.Equal(mirror, data) {
				t.Fatal("case", err)
			}
			if data, err := root.ReadFile(daily); err != nil || !bytes.Equal(start, data) {
				t.Fatal("daily", err)
			}
			if !present(root, "STOP") {
				t.Fatal("stop lost")
			}
		})
	}
}
