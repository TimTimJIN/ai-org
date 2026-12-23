package native_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func allowed(layer, dep string) bool {
	if layer == "knowledge" {
		// Keep filesystem operations behind casestore.
		switch dep {
		case "ai-org/native/internal/casestore", "time", "ai-org/native/internal/catalog", "bytes", "crypto/sha256", "encoding/json", "errors", "fmt", "regexp", "slices", "strings", "unicode", "unicode/utf8":
			return true
		}
		return false
	}
	if layer == "policy" {
		switch dep {
		case "strings", "time", "unicode", "math", "errors", "fmt", "bytes":
			return true
		}
		return false
	}
	if layer == "casestore" {
		return !strings.HasPrefix(dep, "ai-org/")
	}
	if layer == "catalog" {
		return dep == "ai-org/native/internal/casestore" || dep == "ai-org/native/internal/editing" || (!strings.HasPrefix(dep, "ai-org/") && dep != "syscall" && dep != "unsafe" && dep != "os/exec")
	}
	if layer == "editing" {
		switch dep {
		case "ai-org/native/internal/policy", "ai-org/native/internal/casestore":
			return true
		case "os", "unsafe", "syscall", "path/filepath":
			return false
		}
		return !strings.HasPrefix(dep, "ai-org/") && !strings.HasPrefix(dep, "os/") && !strings.HasPrefix(dep, "net")
	}
	return false
}
func TestBoundaries(t *testing.T) {
	err := filepath.WalkDir("internal", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		layer := strings.Split(filepath.ToSlash(path), "/")[1]
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			dep, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if !allowed(layer, dep) {
				t.Errorf("%s imports %s", path, dep)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range [][2]string{{"knowledge", "os"}, {"knowledge", "net/http"}, {"knowledge", "ai-org/native/extensions/dev"}, {"policy", "os"}, {"policy", "ai-org/native/internal/editing"}, {"casestore", "ai-org/native/internal/editing"}, {"editing", "ai-org/native/extensions/dev"}, {"editing", "syscall"}} {
		if allowed(m[0], m[1]) {
			t.Fatal("reverse dependency accepted", m)
		}
	}
}
