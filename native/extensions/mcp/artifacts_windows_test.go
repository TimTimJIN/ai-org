package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArtifactBoundary(t *testing.T) {
	for _, name := range []string{"", ".secret", "..", "../outside", "a/b", "a\\b", "data:ads", "NUL", "alias.", "alias ", "C:\\file"} {
		if validOutput(name) {
			t.Fatalf("accepted %q", name)
		}
	}
	svc := CaseService{Cases: t.TempDir()}
	id := "case-" + strings.Repeat("1", 32)
	folder := filepath.Join(svc.Cases, id)
	dir := filepath.Join(folder, "outputs")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(map[string]any{"id": id, "title": "t", "schema_version": 1, "objective": "", "acceptance": "", "created_at": "t"})
	if e := os.WriteFile(filepath.Join(folder, "TASK.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	data := make([]byte, maxArtifact)
	path := filepath.Join(dir, "sample.bin")
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	meta := published{id, "sample.bin", maxArtifact, fmt.Sprintf("%x", sha256.Sum256(data))}
	if b, e := svc.loadOutput(meta); e != nil || len(b) != maxArtifact {
		t.Fatal(e)
	}
	for _, size := range []int64{-1, maxArtifact - 1, maxArtifact + 1} {
		m := meta
		m.Size = size
		if b, e := svc.loadOutput(m); e == nil || b != nil {
			t.Fatal("size mismatch")
		}
	}
	if err := os.Link(path, filepath.Join(folder, "alias")); err != nil {
		t.Fatal(err)
	}
	if b, e := svc.loadOutput(meta); e == nil || b != nil {
		t.Fatal("accepted hard link")
	}
}

func TestArtifactArguments(t *testing.T) {
	const prefix = `{"project_id":"one","artifact_id":"a"`
	for _, field := range []string{`,"offset":1.5`, `,"offset":false`, `,"offset":1,"offset":2`, `,"offset":"1"`, `,"offset":9223372036854775808`, `,"file":"name"`} {
		if _, _, _, e := readArguments([]byte(prefix+field+"}"), "artifact_id"); e != ErrArguments {
			t.Fatal(field)
		}
	}
	if _, _, n, e := readArguments([]byte(prefix+"}"), "artifact_id"); e != nil || n != 0 {
		t.Fatal("default offset")
	}
	s := CaseService{DB: testJournal(t, "")}
	p := Principal{"one", "client", []string{"artifacts:read"}}
	if b, e := s.CallRead(context.Background(), p, "list_cases", []byte(`{"project_id":"one"}`)); e != ErrDenied || b != nil {
		t.Fatal("wrong scope")
	}
}
