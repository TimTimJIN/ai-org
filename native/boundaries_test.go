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

// Resolve a layer before reading imports so a file without imports still
// requires an explicit dependency policy.
type importRule func(string) bool
type layerPolicy func(string) importRule

func internalPolicy(layer string) importRule {
	switch layer {
	case "knowledge":
		return func(dep string) bool {
			// Keep filesystem operations behind casestore.
			switch dep {
			case "ai-org/native/internal/casestore", "time", "ai-org/native/internal/catalog", "bytes", "crypto/sha256", "encoding/json", "errors", "fmt", "regexp", "slices", "strings", "unicode", "unicode/utf8":
				return true
			}
			return false
		}
	case "policy":
		return func(dep string) bool {
			switch dep {
			case "strings", "time", "unicode", "math", "errors", "fmt", "bytes":
				return true
			}
			return false
		}
	case "batch":
		return func(dep string) bool {
			return dep == "ai-org/native/internal/intake" || internalPolicy("intake")(dep)
		}
	case "preview":
		return func(dep string) bool {
			return slices.Contains([]string{"encoding/csv", "encoding/binary", "path/filepath"}, dep) || internalPolicy("intake")(dep)
		}
	case "allocate":
		return func(dep string) bool {
			return dep == "time" || dep == "strconv" || internalPolicy("intake")(dep)
		}
	case "casetemplate", "intake": // They judge values. The command reads and writes.
		return func(dep string) bool {
			return slices.Contains([]string{"bytes", "encoding/json", "errors", "fmt", "io", "regexp", "slices", "strings", "unicode", "unicode/utf8"}, dep)
		}
	case "auditmark":
		return func(dep string) bool {
			return slices.Contains([]string{"container/list", "context", "encoding/binary", "errors", "io", "maps", "path/filepath", "strings", "sync", "syscall", "time", "unsafe"}, dep)
		}
	case "releasejournal": // It judges the journal. Only promote writes it.
		return func(dep string) bool {
			return slices.Contains([]string{"bufio", "bytes", "encoding/json", "errors", "io", "os", "path/filepath", "regexp", "time", "unicode/utf8"}, dep)
		}
	case "receipt":
		return func(dep string) bool {
			return slices.Contains([]string{"os", "io", "bytes", "syscall", "path/filepath", "unsafe"}, dep)
		}
	case "casestore":
		return func(dep string) bool {
			return !strings.HasPrefix(dep, "ai-org/")
		}
	case "catalog":
		return func(dep string) bool {
			return dep == "ai-org/native/internal/casestore" || dep == "ai-org/native/internal/editing" || (!strings.HasPrefix(dep, "ai-org/") && dep != "syscall" && dep != "unsafe" && dep != "os/exec")
		}
	case "editing":
		return func(dep string) bool {
			switch dep {
			case "ai-org/native/internal/policy", "ai-org/native/internal/casestore":
				return true
			case "os", "unsafe", "syscall", "path/filepath":
				return false
			}
			return !strings.HasPrefix(dep, "ai-org/") && !strings.HasPrefix(dep, "os/") && !strings.HasPrefix(dep, "net")
		}
	}
	return nil
}

// The CLI composes extensions. Only the queue host uses development
// preflight directly. Tests may use additional fixture dependencies.
var extensionImports = map[string][]string{
	"autopilot":  {"internal/receipt", "internal/releasejournal", "extensions/dev", "internal/policy"},
	"desktop":    {"extensions/chatrelay", "internal/casestore", "internal/catalog", "internal/editing"},
	"chatrelay":  {},
	"dev":        {"internal/casestore", "internal/editing", "extensions/dev/branchbind"},
	"mcp":        {"internal/auditmark", "internal/casestore", "internal/catalog", "internal/editing"},
	"progress":   {"internal/allocate", "internal/casestore", "internal/catalog", "internal/editing"},
	"relay":      {"internal/receipt", "internal/casestore", "internal/editing"},
	"schedcheck": {},
}

func extensionPolicy(layer string) importRule {
	imports, ok := extensionImports[layer]
	if !ok {
		return nil
	}
	return func(dep string) bool {
		if !strings.HasPrefix(dep, "ai-org/") {
			return true
		}
		path, ok := strings.CutPrefix(dep, "ai-org/native/")
		return ok && slices.Contains(imports, path)
	}
}

func inspectLayers(dir string, policy layerPolicy) error {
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
		allow := policy(layer)
		if allow == nil {
			return fmt.Errorf("unclassified layer in %s", path)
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
			if !allow(dep) {
				return fmt.Errorf("%s imports %s", path, dep)
			}
		}
		return nil
	})
}

func TestBoundaries(t *testing.T) {
	if err := inspectLayers("internal", internalPolicy); err != nil {
		t.Fatal(err)
	}
	if err := inspectLayers("extensions", extensionPolicy); err != nil {
		t.Fatal(err)
	}
	for _, m := range [][2]string{{"dev", "extensions/autopilot"}, {"relay", "extensions/dev"}, {"relay", "internal/releasejournal"}, {"desktop", "extensions/mcp"}, {"desktop", "extensions/progress"}, {"progress", "extensions/relay"}, {"mcp", "extensions/relay"}, {"autopilot", "internal/editing"}, {"dev", "cmd/ai-org"}, {"unknown", "internal/casestore"}} {
		if allow := extensionPolicy(m[0]); allow != nil && allow("ai-org/native/"+m[1]) {
			t.Fatal("forbidden extension dependency", m)
		}
	}
	if !extensionPolicy("autopilot")("ai-org/native/extensions/dev") {
		t.Fatal("preflight missing")
	}
	for _, m := range [][2]string{{"knowledge", "os"}, {"knowledge", "net/http"}, {"knowledge", "ai-org/native/extensions/dev"}, {"policy", "os"}, {"policy", "ai-org/native/internal/editing"}, {"casestore", "ai-org/native/internal/editing"}, {"editing", "ai-org/native/extensions/dev"}, {"editing", "syscall"}} {
		if allow := internalPolicy(m[0]); allow != nil && allow(m[1]) {
			t.Fatal("reverse dependency accepted", m)
		}
	}
}

func TestInternalFiles(t *testing.T) {
	checkLayerFiles(t, "internal", internalPolicy, []layerFixture{
		{"policy/empty.go", "", true},
		{"receipt/unsafe.go", "import \"os/exec\"", false},
		{"releasejournal/ok.go", `import "bufio"`, true},
		{"releasejournal/bad.go", `import "syscall"`, false},
		{"releasejournal/exec.go", `import "os/exec"`, false},
		{"releasejournal/store.go", `import "ai-org/native/internal/casestore"`, false},
		{"receipt/record.go", "import \"os\"", true},
		{"intake/ok.go", `import "io"`, true},
		{"batch/ok.go", `import "ai-org/native/internal/intake"`, true},
		{"batch/bad.go", `import "ai-org/native/internal/catalog"`, false},
		{"preview/bad.go", `import "os/exec"`, false},
		{"intake/bad.go", `import "os"`, false},
		{"allocate/ok.go", `import "time"`, true},
		{"allocate/bad.go", `import "os/exec"`, false},
		{"casetemplate/bad.go", `import "ai-org/native/internal/casestore"`, false},
		{"catalog/ok.go", `import "ai-org/native/internal/editing"`, true},
		{"unknown/empty.go", "", false},
		{"unknown/nested/empty_linux.go", "", false},
		{"root.go", "", false},
		{"unknown/fixture_test.go", "", true},
		{"editing/nested/bad_linux.go", `import x "ai-org/native/extensions/dev"`, false},
		{"casestore/bad.go", `import _ "ai-org/native/internal/editing"`, false},
		{"knowledge/bad.go", `import . "os"`, false},
		{"policy/bad.go", `import "net/http"`, false},
		{"catalog/bad.go", `import "os/exec"`, false},
	})
}

type layerFixture struct {
	file, src string
	allowed   bool
}

func TestExtensionFiles(t *testing.T) {
	checkLayerFiles(t, "extensions", extensionPolicy, []layerFixture{
		{"dev/ok.go", "import \"ai-org/native/internal/editing\"", true},
		{"dev/child/bad_linux.go", "import alias \"ai-org/native/extensions/autopilot\"", false},
		{"desktop/bad.go", "import _ \"ai-org/native/extensions/mcp\"", false},
		{"relay/bad.go", "import . \"ai-org/native/cmd/ai-org\"", false},
		{"unknown/empty.go", "", false},
		{"dev/fixture_test.go", "import \"ai-org/native/extensions/autopilot\"", true},
	})
}
func checkLayerFiles(t *testing.T, base string, rule layerPolicy, fixtures []layerFixture) {
	t.Helper()
	for _, tc := range fixtures {
		t.Run(tc.file, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), base)
			file := filepath.Join(dir, tc.file)
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("package sample\n"+tc.src+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := inspectLayers(dir, rule); (err == nil) != tc.allowed {
				t.Fatal(tc, err)
			}
		})
	}
}
