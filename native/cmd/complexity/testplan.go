package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Static suggestions across build tags. Matching bodies are review candidates,
// never permission to remove a test or skip platform-specific verification.
type testPlan struct {
	AdvisoryOnly bool
	TestBodies   int
	Matches      [][2]string
	Candidates   []candidate
}
type candidate struct {
	File  string
	Line  int
	Kind  string
	Sizes []int64
}

func suggest(expr *ast.BinaryExpr) (string, []int64) {
	switch expr.Op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
	default:
		return "", nil
	}
	for _, pair := range [][2]ast.Expr{{expr.X, expr.Y}, {expr.Y, expr.X}} {
		if id, ok := pair[0].(*ast.Ident); ok && id.Name == "err" {
			if other, ok := pair[1].(*ast.Ident); ok && other.Name == "nil" {
				return "error-path", nil
			}
		}
		call, ok := pair[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			continue
		}
		id, ok := call.Fun.(*ast.Ident)
		lit, integer := pair[1].(*ast.BasicLit)
		if !ok || id.Name != "len" || !integer || lit.Kind != token.INT {
			continue
		}
		n, err := strconv.ParseInt(lit.Value, 0, 63)
		if err != nil {
			continue
		}
		if n == 0 {
			return "length", []int64{0, 1}
		}
		return "length", []int64{n - 1, n, n + 1}
	}
	return "", nil
}

// Use the ordinary *testing.T spelling. Import aliases, dot imports and
// generated wrappers need manual inspection.
func testBody(fn *ast.FuncDecl) bool {
	name := fn.Name.Name
	if fn.Recv != nil || fn.Body == nil || len(fn.Body.List) == 0 || !strings.HasPrefix(name, "Test") || name == "TestMain" || fn.Type.Results != nil || fn.Type.TypeParams != nil {
		return false
	}
	r, _ := utf8.DecodeRuneInString(name[4:])
	params := fn.Type.Params.List
	if unicode.IsLower(r) || len(params) != 1 || len(params[0].Names) > 1 {
		return false
	}
	ptr, ok := params[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	typ, ok := ptr.X.(*ast.SelectorExpr)
	if !ok || typ.Sel.Name != "T" {
		return false
	}
	pkg, ok := typ.X.(*ast.Ident)
	return ok && pkg.Name == "testing"
}

func planTests(root string) (testPlan, error) {
	p := testPlan{AdvisoryOnly: true}
	seen := map[string]string{}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "vendor" || d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(name, ".go") {
			return nil
		}
		relative, e := filepath.Rel(root, name)
		if e != nil {
			return e
		}
		file := filepath.ToSlash(relative)
		fset := token.NewFileSet()
		f, e := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if e != nil {
			return e
		}
		if !strings.HasSuffix(name, "_test.go") {
			ast.Inspect(f, func(n ast.Node) bool {
				if b, ok := n.(*ast.BinaryExpr); ok {
					if kind, sizes := suggest(b); kind != "" {
						p.Candidates = append(p.Candidates, candidate{file, fset.PositionFor(b.Pos(), false).Line, kind, sizes})
					}
				}
				return true
			})
			return nil
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !testBody(fn) {
				continue
			}
			var buf bytes.Buffer
			if e := printer.Fprint(&buf, token.NewFileSet(), fn.Body); e != nil {
				return e
			}
			p.TestBodies++
			key := filepath.Dir(file) + "\x00" + f.Name.Name + "\x00" + buf.String()
			loc := file + "#" + fn.Name.Name
			if prev, ok := seen[key]; ok {
				p.Matches = append(p.Matches, [2]string{prev, loc})
			} else {
				seen[key] = loc
			}
		}
		return nil
	})
	if err != nil {
		return testPlan{}, err
	}
	return p, nil
}
