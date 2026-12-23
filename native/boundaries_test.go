package native_test

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// The CLI composes extensions. Only the queue host uses development
// preflight directly. Tests may use additional fixture dependencies.
var extensionImports = map[string][]string{
	"autopilot": {"extensions/dev", "internal/policy"},
	"desktop":   {"internal/casestore", "internal/catalog", "internal/editing"},
	"dev":       {"internal/casestore", "internal/editing"},
	"mcp":       {"internal/casestore", "internal/catalog", "internal/editing"},
	"relay":     {"internal/casestore", "internal/editing"},
}

func extensionAllowed(layer, dep string) bool {
	imports, ok := extensionImports[layer]
	if !ok {
		return false
	}
	if !strings.HasPrefix(dep, "ai-org/") {
		return true
	}
	path, ok := strings.CutPrefix(dep, "ai-org/native/")
	return ok && slices.Contains(imports, path)
}

func inspectLayers(dir string, allow func(string, string) bool) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, e := filepath.Rel(dir, path)
		if e != nil {
			return e
		}
		layer := strings.Split(filepath.ToSlash(rel), "/")[0]
		if filepath.Base(dir) == "extensions" {
			if _, ok := extensionImports[layer]; !ok {
				return fmt.Errorf("unclassified extension %s", layer)
			}
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			dep, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if !allow(layer, dep) {
				return fmt.Errorf("%s imports %s", path, dep)
			}
		}
		return nil
	})
}

func TestBoundaries(t *testing.T) {
	if err := inspectLayers("internal", allowed); err != nil {
		t.Fatal(err)
	}
	if err := inspectLayers("extensions", extensionAllowed); err != nil {
		t.Fatal(err)
	}
	for _, m := range [][2]string{{"dev", "extensions/autopilot"}, {"relay", "extensions/dev"}, {"desktop", "extensions/mcp"}, {"mcp", "extensions/relay"}, {"autopilot", "internal/editing"}, {"dev", "cmd/ai-org"}, {"unknown", "internal/casestore"}} {
		if extensionAllowed(m[0], "ai-org/native/"+m[1]) {
			t.Fatal("forbidden extension dependency", m)
		}
	}
	if !extensionAllowed("autopilot", "ai-org/native/extensions/dev") {
		t.Fatal("preflight missing")
	}
	for _, m := range [][2]string{{"knowledge", "os"}, {"knowledge", "net/http"}, {"knowledge", "ai-org/native/extensions/dev"}, {"policy", "os"}, {"policy", "ai-org/native/internal/editing"}, {"casestore", "ai-org/native/internal/editing"}, {"editing", "ai-org/native/extensions/dev"}, {"editing", "syscall"}} {
		if allowed(m[0], m[1]) {
			t.Fatal("reverse dependency accepted", m)
		}
	}
}

func TestExtensionFiles(t *testing.T) {
	for _, tc := range []struct {
		file, src string
		allowed   bool
	}{
		{"dev/ok.go", "import \"ai-org/native/internal/editing\"", true},
		{"dev/child/bad_linux.go", "import alias \"ai-org/native/extensions/autopilot\"", false},
		{"desktop/bad.go", "import _ \"ai-org/native/extensions/mcp\"", false},
		{"relay/bad.go", "import . \"ai-org/native/cmd/ai-org\"", false},
		{"unknown/empty.go", "", false},
		{"dev/fixture_test.go", "import \"ai-org/native/extensions/autopilot\"", true},
	} {
		t.Run(tc.file, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "extensions")
			file := filepath.Join(dir, tc.file)
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("package sample\n"+tc.src+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := inspectLayers(dir, extensionAllowed); (err == nil) != tc.allowed {
				t.Fatal(tc, err)
			}
		})
	}
}
