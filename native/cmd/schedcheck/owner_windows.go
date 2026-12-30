package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"path/filepath"
	"strings"
)

// Observe never creates the gate. This snapshot is not proof of token ownership.
func codexOwner(data, id string) bool {
	store, err := casestore.Open(filepath.Join(data, "cases"), id)
	if err != nil {
		return false
	}
	defer store.Close()
	s, err := editing.New(store).Observe()
	return err == nil && s.State == "active" && !s.Needs && s.Owner != nil && strings.HasPrefix(strings.ToLower(*s.Owner), "codex")
}
