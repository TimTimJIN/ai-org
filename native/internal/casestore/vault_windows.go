package casestore

import (
	"path/filepath"
	"strings"
	"syscall"
)

// PublishKnowledge publishes Markdown files only, into a new directory.
// Require an existing trusted parent; never create or follow a redirected leaf.
func PublishKnowledge(dest string, files map[string][]byte) error {
	leaf := filepath.Base(dest)
	base, _, _ := strings.Cut(leaf, ".")
	if reservedKnowledge.MatchString(strings.ToLower(strings.TrimRight(base, " ")) + ".json") {
		return ErrName
	}
	if !filepath.IsAbs(dest) || dest != filepath.Clean(dest) || !filepath.IsLocal(leaf) || strings.ContainsAny(leaf, "<>:\"/\\|?*") || strings.TrimRight(leaf, " .") != leaf {
		return ErrName
	}
	wide, e := syscall.UTF16FromString(leaf)
	if e != nil || len(wide) > 256 {
		return ErrName
	}
	if _, ok := files["INDEX.md"]; !ok {
		return ErrName
	}
	for name := range files {
		if name == "INDEX.md" {
			continue
		}
		id, ok := strings.CutSuffix(name, ".md")
		if !ok || id == "index" || !validKnowledgeName(id+".json") {
			return ErrName
		}
	}
	return publishDirectory(filepath.Dir(dest), leaf, ".knowledge-", nil, files, 0)
}
