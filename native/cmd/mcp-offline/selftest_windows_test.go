package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestStandalone(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TEMP", base)
	t.Setenv("TMP", base)
	t.Setenv("PATH", "")
	ctx := context.Background()
	for _, name := range []string{"new-fixture", "self-test"} {
		var out, diag bytes.Buffer
		if run(ctx, []string{name, base}, &out, &diag) != 2 || out.Len() != 0 {
			t.Fatal("accepted path")
		}
		diag.Reset()
		if run(ctx, []string{name}, &out, &diag) != 0 || diag.Len() != 0 {
			t.Fatal(name)
		}
		var result struct{ Fixture string }
		if json.Unmarshal(out.Bytes(), &result) != nil || filepath.Dir(result.Fixture) != base || !synthetic(result.Fixture) {
			t.Fatal("fixture")
		}
		for _, cmd := range []string{"pending", "verify-audit", "check-jobs", "check-bindings", "status"} {
			out.Reset()
			if run(ctx, []string{"--fixture", result.Fixture, cmd}, &out, &diag) != 0 || diag.Len() != 0 || !json.Valid(out.Bytes()) {
				t.Fatal(cmd)
			}
		}
	}
}
