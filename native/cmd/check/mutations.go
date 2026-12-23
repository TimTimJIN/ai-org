package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Mutate only a disposable overlay. A build failure is not a detected defect.
func mutations() {
	dir, e := os.MkdirTemp("", "policy-test")
	if e != nil {
		panic(e)
	}
	defer os.RemoveAll(dir)
	src, e := filepath.Abs("internal/policy/policy.go")
	if e != nil {
		panic(e)
	}
	original := string(read(src))
	dst := filepath.Join(dir, "policy.go")
	overlay := filepath.Join(dir, "overlay.json")
	data, e := json.Marshal(map[string]any{"Replace": map[string]string{src: dst}})
	if e != nil {
		panic(e)
	}
	if e = os.WriteFile(overlay, data, 0600); e != nil {
		panic(e)
	}
	for _, m := range []struct{ expr, mutant, test string }{
		{"enabled && due && CanAcquire(active, occupied)", "false", "TestPreview"},
		{"active && !occupied", "false", "TestPermissionLifecycle"},
		{"active && !pending", "true", "TestPermissionLifecycle"},
		{`current != "" && current == expected`, "true", "TestRecoverRejectsStaleClaimAndRecordsReason"},
		{`actor == implementer`, "true", "TestReleaseTurnRotatesOnce"},
	} {
		if strings.Count(original, m.expr) != 1 {
			panic("mutation target missing " + m.expr)
		}
		if e = os.WriteFile(dst, []byte(strings.Replace(original, m.expr, m.mutant, 1)), 0600); e != nil {
			panic(e)
		}
		target := "./internal/editing"
		if m.test == "TestPreview" {
			target = "./extensions/autopilot"
		}
		out := run("", "", 1, "go", "test", "-count=1", "-overlay", overlay, "-run", "^"+m.test+"$", target)
		if !strings.Contains(out, "--- FAIL: "+m.test+" (") {
			panic(out)
		}
		fmt.Println("mutation detected", m.expr)
	}
}
