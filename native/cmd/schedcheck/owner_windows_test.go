package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func prepareOwner(t *testing.T, data string) {
	root := filepath.Join(data, "cases")
	put(t, filepath.Join(root, id, "TASK.json"), fmt.Sprintf(`{"id":%q,"schema_version":1,"title":"","objective":"","acceptance":"","created_at":""}`, id), time.Now())
	if codexOwner(data, id) {
		t.Fatal("no owner")
	}
	if _, err := os.Stat(filepath.Join(root, id, ".editing")); !os.IsNotExist(err) {
		t.Fatal("created gate", err)
	}
	store, err := casestore.Open(root, id)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := editing.New(store).Acquire("Codex test"); err != nil {
		t.Fatal(err)
	}
}
