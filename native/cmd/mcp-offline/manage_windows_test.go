package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalManageCLI(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TEMP", tmp)
	t.Setenv("TMP", tmp)
	invoke := func(want int, args ...string) []byte {
		t.Helper()
		var out, diag bytes.Buffer
		if got := run(context.Background(), args, &out, &diag); got != want || got != 0 && out.Len() != 0 {
			t.Fatal(got, want)
		}
		return out.Bytes()
	}
	var f struct{ Fixture string }
	if json.Unmarshal(invoke(0, "self-test"), &f) != nil {
		t.Fatal("fixture")
	}
	call := func(want int, cmd string, tail ...string) []byte {
		t.Helper()
		return invoke(want, append([]string{"--fixture", f.Fixture, cmd}, tail...)...)
	}
	var list struct {
		Registrations []struct {
			ID string `json:"draft_id"`
		}
	}
	if json.Unmarshal(call(0, "pending"), &list) != nil || len(list.Registrations) != 1 {
		t.Fatal("list")
	}
	id := list.Registrations[0].ID
	var review struct {
		Digest string `json:"accept_digest"`
	}
	if json.Unmarshal(call(0, "show-draft", "synthetic", id), &review) != nil || len(review.Digest) != 64 {
		t.Fatal("review")
	}
	call(1, "show-draft", "other", id)
	call(2, "confirm-case", "synthetic", id)
	call(1, "confirm-case", "synthetic", id, "stale")
	call(0, "confirm-case", "synthetic", id, review.Digest)
	call(0, "bind-case", "synthetic", "case-"+id)
	call(1, "bind-case", "synthetic", "../bad")
	name := "試験.txt"
	path := filepath.Join(f.Fixture, "cases", "case-"+id, "outputs", name)
	if e := os.WriteFile(path, []byte("test"), 0600); e != nil {
		t.Fatal(e)
	}
	call(1, "publish", "synthetic", "case-"+id, "../"+name)
	call(1, "publish", "other", "case-"+id, name)
	first := call(0, "publish", "synthetic", "case-"+id, name)
	second := call(0, "publish", "synthetic", "case-"+id, name)
	if !bytes.Equal(first, second) || len(first) < 32 {
		t.Fatal("publication changed")
	}
}
