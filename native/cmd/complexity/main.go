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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
func regress(now, base map[string]score) bool {
	for pkg, s := range now {
		old, ok := base[pkg]
		// Legacy snapshots recorded only the number of import declarations.
		if old.Imports != nil {
			for _, dep := range s.Imports {
				if !slices.Contains(old.Imports, dep) {
					return true
				}
			}
		}
		if !ok || s.DuplicateBodies > old.DuplicateBodies || s.Functions > old.Functions || s.Max > old.Max || s.Branches > old.Branches || s.Edges > old.Edges || s.Files > old.Files {
			return true
		}
	}
	return false
}
func main() {
	if len(os.Args) > 2 {
		os.Exit(2)
	}
	report, err := scan(".")
	if err != nil {
		panic(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(report); err != nil {
		panic(err)
	}
	if len(os.Args) == 2 {
		b, e := os.ReadFile(os.Args[1])
		var base map[string]score
		if e != nil || json.Unmarshal(b, &base) != nil || len(base) == 0 {
			os.Exit(2)
		}
		if regress(report, base) {
			fmt.Fprintln(os.Stderr, "structural increase: review required")
			os.Exit(1)
		}
	}
}
