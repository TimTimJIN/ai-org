package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInterrupted(t *testing.T) {
	if b := os.Getenv("PROMOTE_SYNTHETIC"); b != "" {
		var r release
		if json.Unmarshal([]byte(b), &r) != nil || !strings.HasPrefix(r.Data, os.TempDir()) || !strings.HasPrefix(r.Base, os.TempDir()) || r.From != "v1.0.0" || r.To != "v1.0.1" {
			t.Fatal("fixture")
		}
		n := 0
		_ = exclusive(filepath.Join(r.Base, "release.lock"), func() error {
			return r.switchVersion(func(string) error {
				n++
				if n == 3 {
					os.Exit(17)
				}
				return nil
			}, "fixture")
		})
		t.Fatal("unexpected")
	}
	r := synthetic(t)
	b, e := json.Marshal(r)
	must(t, e)
	c := exec.Command(os.Args[0], "-test.run=^TestInterrupted$")
	c.Env = append(os.Environ(), "PROMOTE_SYNTHETIC="+string(b))
	var x *exec.ExitError
	if !errors.As(c.Run(), &x) || x.ExitCode() != 17 {
		t.Fatal("child")
	}
	if absent(filepath.Join(r.Base, "release-pending.json")) || previous(r.Base) != r.From {
		t.Fatal("lost journal")
	}
	if exclusive(filepath.Join(r.Base, "release.lock"), func() error { return nil }) != busy {
		t.Fatal("stale lock ignored")
	}
	v, e := r.current()
	must(t, e)
	if v != r.To {
		t.Fatal(v)
	}
}
