package main

import (
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Exercise the real dispatcher and settings resolution without opening a
// window, accessing a live case or changing the current user's settings.
func TestDesktopRoute(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "サンプル data")
	cfg := filepath.Join(base, "settings.json")
	t.Setenv("AI_ORG_CONFIG", cfg)
	t.Setenv("AI_ORG_DATA", "")
	launcherError := errors.New("synthetic desktop failure")
	calls := 0
	open := func(c catalog.Catalog) error {
		calls++
		if c.Cases != filepath.Join(root, "cases") {
			t.Fatal("wrong case directory")
		}
		return launcherError
	}
	verify := func(allowed bool, args ...string) {
		t.Helper()
		calls = 0
		e := dispatch(append([]string{"desktop"}, args...), io.Discard, open)
		if allowed {
			if calls != 1 || e != launcherError {
				t.Fatal("lost launch result")
			}
		} else if calls != 0 || e == nil {
			t.Fatal("unexpected launch")
		}
	}
	verify(false)
	for _, bad := range []string{"{", "{}", `{"data":"relative"}`} {
		check(t, os.WriteFile(cfg, []byte(bad), 0600))
		verify(false)
	}
	t.Setenv("AI_ORG_DATA", root)
	verify(true)
	verify(false, "extra")
	t.Setenv("AI_ORG_DATA", "")
	raw, e := json.Marshal(map[string]string{"data": root})
	check(t, e)
	check(t, os.WriteFile(cfg, append([]byte("\ufeff"), raw...), 0600))
	verify(true)
	t.Setenv("AI_ORG_DATA", "relative")
	verify(false)
	t.Setenv("AI_ORG_DATA", "")
	t.Setenv("AI_ORG_CONFIG", "")
	t.Setenv("USERPROFILE", base)
	check(t, os.Mkdir(filepath.Join(base, ".ai-org"), 0700))
	check(t, os.WriteFile(filepath.Join(base, ".ai-org", "config.json"), raw, 0600))
	verify(true)
	if _, e = os.Stat(root); !os.IsNotExist(e) {
		t.Fatal("launcher created data")
	}
}
