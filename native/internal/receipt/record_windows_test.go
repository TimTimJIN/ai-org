package receipt

import (
	"os"
	"testing"
)

func TestPending(t *testing.T) {
	for _, mode := range []string{"ok", "changed", "busy", "replaced", "linked", "other"} {
		t.Run(mode, func(t *testing.T) {
			dir, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			name := "PENDING"
			if mode == "other" {
				name = "OTHER"
			}
			raw := []byte("fixture")
			if err := dir.WriteFile(name, raw, 0600); err != nil {
				t.Fatal(err)
			}
			info, err := dir.Lstat(name)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "changed":
				err = dir.WriteFile(name, []byte("changed"), 0600)
			case "busy":
				reader, e := dir.Open(name)
				if e != nil {
					t.Fatal(e)
				}
				defer reader.Close()
			case "replaced":
				if err = dir.Rename(name, "prior"); err != nil {
					t.Fatal(err)
				}
				err = dir.WriteFile(name, raw, 0600)
			case "linked":
				err = dir.Link(name, "other")
			}
			if err != nil {
				t.Fatal(err)
			}
			if Release(dir, name, info, raw) != (mode == "ok") {
				t.Fatal("wrong release")
			}
			got, err := dir.ReadFile(name)
			if mode == "ok" {
				if !os.IsNotExist(err) {
					t.Fatal("not removed")
				}
			} else {
				if mode == "changed" {
					raw = []byte("changed")
				}
				if err != nil || string(got) != string(raw) {
					t.Fatal("changed record")
				}
			}
		})
	}
}
