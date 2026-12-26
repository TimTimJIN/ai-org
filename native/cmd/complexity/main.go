// Command complexity reports a reproducible structural baseline for Go code.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type score struct {
	Files, Functions, Branches, Max, Edges, DuplicateBodies int
	Imports                                                 []string
}

func paths(body *ast.BlockStmt) int {
	n := 1
	ast.Inspect(body, func(node ast.Node) bool {
		switch v := node.(type) {
		case *ast.FuncLit:
			return false // Nested closures receive their own score.
		case *ast.IfStmt, *ast.RangeStmt, *ast.ForStmt:
			n++
		case *ast.CaseClause:
			if v.List != nil {
				n++
			}
		case *ast.CommClause:
			if v.Comm != nil {
				n++
			}
		case *ast.BinaryExpr:
			if v.Op == token.LAND || v.Op == token.LOR {
				n++
			}
		}
		return true
	})
	return n
}
func scan(root string) (map[string]score, error) {
	result := map[string]score{}
	seen := map[string]map[string]bool{}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "vendor" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		f, e := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if e != nil {
			return e
		}
		dir, e := filepath.Rel(root, filepath.Dir(name))
		if e != nil {
			return e
		}
		key := filepath.ToSlash(dir)
		if seen[key] == nil {
			seen[key] = map[string]bool{}
		}
		s := result[key]
		s.Files++
		s.Edges += len(f.Imports)
		if s.Imports == nil {
			s.Imports = []string{}
		}
		for _, spec := range f.Imports {
			dep, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			s.Imports = append(s.Imports, dep)
		}
		ast.Inspect(f, func(node ast.Node) bool {
			var body *ast.BlockStmt
			switch fn := node.(type) {
			case *ast.FuncDecl:
				body = fn.Body
			case *ast.FuncLit:
				body = fn.Body
			}
			if body != nil {
				// Count copies beyond the first within each package. Ignore
				// trivial bodies and normalize comments and source positions.
				if len(body.List) >= 3 {
					var buf bytes.Buffer
					if err := printer.Fprint(&buf, token.NewFileSet(), body); err != nil {
						e = err
						return false
					}
					if seen[key][buf.String()] {
						s.DuplicateBodies++
					}
					seen[key][buf.String()] = true
				}
				n := paths(body)
				s.Max = max(s.Max, n)
				s.Branches += n - 1
				s.Functions++
			}
			return true
		})
		result[key] = s
		return e
	})
	if len(result) == 0 && err == nil {
		err = fmt.Errorf("no Go sources")
	}
	for pkg, s := range result {
		slices.Sort(s.Imports)
		s.Imports = slices.Compact(s.Imports)
		result[pkg] = s
	}
	return result, err
}

// An increase is a review signal. Never merge decreases in other packages
// into it or silently treat a legacy dependency list as a known empty set.
type increase struct {
	Package, Metric string
	Before, After   int
	Dependency      string `json:",omitempty"`
}

func increases(now, base map[string]score) []increase {
	out := []increase{}
	for _, pkg := range slices.Sorted(maps.Keys(now)) {
		s := now[pkg]
		old, ok := base[pkg]
		if !ok {
			out = append(out, increase{pkg, "Package", 0, 1, ""})
			continue
		}
		for _, v := range []increase{
			{pkg, "Files", old.Files, s.Files, ""},
			{pkg, "Functions", old.Functions, s.Functions, ""},
			{pkg, "Branches", old.Branches, s.Branches, ""},
			{pkg, "Max", old.Max, s.Max, ""},
			{pkg, "Edges", old.Edges, s.Edges, ""},
			{pkg, "DuplicateBodies", old.DuplicateBodies, s.DuplicateBodies, ""},
		} {
			if v.After > v.Before {
				out = append(out, v)
			}
		}
		if old.Imports != nil {
			for _, dep := range s.Imports {
				if !slices.Contains(old.Imports, dep) {
					out = append(out, increase{pkg, "Import", 0, 1, dep})
				}
			}
		}
	}
	return out
}

func compare(report map[string]score, path string, review bool) int {
	b, err := os.ReadFile(path)
	var base map[string]score
	if err != nil || json.Unmarshal(b, &base) != nil || len(base) == 0 {
		return 2
	}
	changes := increases(report, base)
	if review {
		if json.NewEncoder(os.Stdout).Encode(changes) != nil {
			return 2
		}
		return 0
	}
	if len(changes) == 0 {
		return 0
	}
	if json.NewEncoder(os.Stderr).Encode(changes) != nil {
		return 2
	}
	return 1
}

func main() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "-test-plan" {
		plan, err := planTests(".")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if json.NewEncoder(os.Stdout).Encode(plan) != nil {
			os.Exit(2)
		}
		return
	}
	if len(args) == 2 && args[0] == "-functions" {
		out, err := functions(".", args[1], time.Now().Format(time.DateOnly))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if json.NewEncoder(os.Stdout).Encode(out) != nil {
			os.Exit(2)
		}
		return
	}
	review := len(args) == 2 && args[0] == "-review"
	if len(args) > 1 && !review {
		os.Exit(2)
	}
	report, err := scan(".")
	if err != nil {
		panic(err)
	}
	if !review && json.NewEncoder(os.Stdout).Encode(report) != nil {
		os.Exit(2)
	}
	if len(args) > 0 {
		os.Exit(compare(report, args[len(args)-1], review))
	}
}
