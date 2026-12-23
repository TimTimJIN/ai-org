package knowledge

import (
	"ai-org/native/internal/casestore"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKnowledgeExport(t *testing.T) {
	root := t.TempDir()
	parent := t.TempDir()
	target := filepath.Join(parent, "日本語😀")
	if n, e := Export(root, target); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if b, e := os.ReadFile(filepath.Join(target, "INDEX.md")); e != nil || string(b) != "# Knowledge index\r\n\r\n" {
		t.Fatal(e)
	}
	if _, e := Add(root, sample("a", "")); e != nil {
		t.Fatal(e)
	}
	if _, e := Add(root, sample("a-2", `,"refs":["a"],"supersedes":"a"`)); e != nil {
		t.Fatal(e)
	}
	a, b := filepath.Join(parent, "first"), filepath.Join(parent, "again")
	for _, dest := range []string{a, b} {
		if n, e := Export(root, dest); e != nil || n != 2 {
			t.Fatal(n, e)
		}
		if names, e := os.ReadDir(dest); e != nil || len(names) != 3 {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"a.md", "a-2.md", "INDEX.md"} {
		x, e := os.ReadFile(filepath.Join(a, name))
		if e != nil {
			t.Fatal(e)
		}
		y, e := os.ReadFile(filepath.Join(b, name))
		if e != nil || !bytes.Equal(x, y) || !bytes.Contains(x, []byte("日本語😀")) {
			t.Fatal(name, e)
		}
	}
	if e := os.WriteFile(filepath.Join(a, "a.md"), []byte("edited"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := Export(root, a); e == nil {
		t.Fatal("replaced")
	}
	if data, e := os.ReadFile(filepath.Join(a, "a.md")); e != nil || string(data) != "edited" {
		t.Fatal("lost edit")
	}
}

func TestKnowledgeExportRace(t *testing.T) {
	root, parent := t.TempDir(), t.TempDir()
	if _, e := Add(root, sample("a", "")); e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(parent, "vault")
	results := make(chan error, 8)
	for range 8 {
		go func() { _, e := Export(root, dest); results <- e }()
	}
	winners := 0
	for range 8 {
		if <-results == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatal(winners)
	}
	if names, e := os.ReadDir(parent); e != nil || len(names) != 1 {
		t.Fatal("staging", e, len(names))
	}
	if names, e := os.ReadDir(dest); e != nil || len(names) != 2 {
		t.Fatal("incomplete", e)
	}
}

func TestKnowledgeExportBoundary(t *testing.T) {
	root, parent := t.TempDir(), t.TempDir()
	target := filepath.Join(parent, "new")
	if _, e := Add(root, sample("index", "")); e != nil {
		t.Fatal(e)
	}
	if _, e := Export(root, target); e == nil {
		t.Fatal("index collision")
	}
	for _, name := range []string{"../bad.md", "INDEX.MD", "index.md", "file.txt", "aux.md", "a:b.md"} {
		if e := casestore.PublishKnowledge(target, map[string][]byte{"INDEX.md": nil, name: nil}); e == nil {
			t.Fatal(name)
		}
	}
	if _, e := os.Stat(target); !os.IsNotExist(e) {
		t.Fatal("partial")
	}
	for _, name := range []string{"con.txt", "PRN.data", "dest.", "bad:name", strings.Repeat("a", 256)} {
		if e := casestore.PublishKnowledge(filepath.Join(parent, name), map[string][]byte{"INDEX.md": nil}); e == nil {
			t.Fatal(name)
		}
	}
	link := filepath.Join(parent, "linked")
	outside := t.TempDir()
	if e := os.Symlink(outside, link); e != nil {
		t.Skip(e)
	}
	if _, e := Export(t.TempDir(), filepath.Join(link, "vault")); e == nil {
		t.Fatal("redirected parent")
	}
	if _, e := os.Stat(filepath.Join(outside, "vault")); !os.IsNotExist(e) {
		t.Fatal("escaped")
	}
}
func TestKnowledgeExportMissingMetadata(t *testing.T) {
	root, parent := t.TempDir(), t.TempDir()
	if _, e := Add(root, sample("a", "")); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "records", "z.json"), sample("z", ""), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := Export(root, filepath.Join(parent, "vault")); e == nil {
		t.Fatal("incomplete record")
	}
	if files, e := os.ReadDir(parent); e != nil || len(files) != 0 {
		t.Fatal("partial export")
	}
}
