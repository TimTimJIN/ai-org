package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func previous(base string) string {
	b, e := os.ReadFile(filepath.Join(base, "release-previous.txt"))
	if e != nil {
		return ""
	}
	return string(b)
}

// The scheduled command uses the data pointer, never a development checkout.
func dispatch(data, base, python string, run bool) error {
	if !filepath.IsAbs(data) || !filepath.IsAbs(base) || !filepath.IsAbs(python) || !plain(python, false) {
		return invalid
	}
	r := release{Data: data, Base: base}
	return exclusive(filepath.Join(base, "release.lock"), func() error {
		if !absent(filepath.Join(base, "release-pending.json")) {
			return busy
		}
		tag, e := r.current()
		if e != nil {
			return e
		}
		home := filepath.Join(base, tag)
		script := filepath.Join(home, "extensions", "autopilot", "autopilot.py")
		if !plain(script, false) {
			return invalid
		}
		if !run {
			fmt.Println(tag)
			return nil
		}
		c := exec.Command(python, script, "tick", "--log")
		c.Dir = home
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	})
}
