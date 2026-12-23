package autopilot

import (
	"bytes"
	"os"
	"testing"
)

func TestAppendStart(t *testing.T) {
	for _, kind := range []string{"ok", "competing", "stale", "replaced", "linked", "grew", "stop"} {
		t.Run(kind, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			const name = "sample.jsonl"
			const guard = name + ".starting"
			old := []byte("previous\r\n")
			row := []byte("new\n")
			put := func(n string, b []byte) {
				if err := root.WriteFile(n, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			put(name, old)
			if kind == "linked" {
				if err := root.Link(name, "other"); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "stale" {
				put(guard, []byte("other"))
			}
			want := bytes.Clone(old)
			err = appendStart(root, name, old, row, func() bool {
				switch kind {
				case "competing":
					if e := appendStart(root, name, old, row, func() bool { return true }); e == nil {
						t.Fatal("concurrent write")
					}
				case "replaced":
					if e := root.Rename(guard, "origin"); e != nil {
						t.Fatal(e)
					}
					put(guard, []byte("other"))
				case "grew":
					want = append(want, []byte("external\n")...)
					put(name, want)
				case "stop":
					return false
				}
				return true
			})
			ok := kind == "ok" || kind == "competing"
			if ok {
				want = append(want, row...)
			}
			if actual, e := root.ReadFile(name); e != nil || !bytes.Equal(actual, want) || (err == nil) != ok {
				t.Fatal(string(actual), err, e)
			}
			if kind == "stale" || kind == "replaced" {
				if b, e := root.ReadFile(guard); e != nil || string(b) != "other" {
					t.Fatal("foreign guard")
				}
			} else if present(root, guard) {
				t.Fatal("guard not released")
			}
		})
	}
}
