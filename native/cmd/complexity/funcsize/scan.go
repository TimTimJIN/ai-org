package funcsize

import (
	"cmp"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"slices"
	"strings"
)

type Key struct {
	Package, Receiver, Name string
	Literal                 bool
}

type Func struct {
	Key   Key
	Value int
	File  string
	Line  int
}

func compareKey(a, b Key) int {
	if n := cmp.Or(cmp.Compare(a.Package, b.Package), cmp.Compare(a.Receiver, b.Receiver), cmp.Compare(a.Name, b.Name)); n != 0 {
		return n
	}
	if a.Literal == b.Literal {
		return 0
	}
	if a.Literal {
		return 1
	}
	return -1
}

// Scan measures all source variants without applying build constraints.
func Scan(fsys fs.FS) ([]Func, error) {
	if fsys == nil {
		return nil, errors.New("ファイルシステムがありません")
	}
	out := []Func{}
	found := false
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && (d.Name() == "vendor" || d.Name() == "testdata") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		found = true
		src, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, src, parser.SkipObjectResolution)
		if err != nil {
			return errors.New("Go の構文に誤りがあります: " + name)
		}
		for _, decl := range file.Decls {
			key := Key{Package: path.Dir(name)}
			if f, ok := decl.(*ast.FuncDecl); ok {
				if f.Body == nil {
					continue
				}
				key.Name = f.Name.Name
				if f.Recv != nil && len(f.Recv.List) > 0 {
					key.Receiver = receiver(f.Recv.List[0].Type)
				}
			}
			out = measure(out, set, name, key, decl)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("Go ファイルがありません")
	}
	slices.SortFunc(out, func(a, b Func) int {
		return cmp.Or(compareKey(a.Key, b.Key), cmp.Compare(b.Value, a.Value), cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
	})
	return out, nil
}

func receiver(x ast.Expr) string {
	for {
		switch t := x.(type) {
		case *ast.Ident:
			return t.Name
		case *ast.ParenExpr:
			x = t.X
		case *ast.StarExpr:
			x = t.X
		case *ast.IndexExpr:
			x = t.X
		case *ast.IndexListExpr:
			x = t.X
		default:
			return ""
		}
	}
}

func measure(out []Func, set *token.FileSet, file string, key Key, node ast.Node) []Func {
	var body *ast.BlockStmt
	switch f := node.(type) {
	case *ast.FuncDecl:
		body = f.Body
	case *ast.FuncLit:
		body = f.Body
	}
	root := node
	if body != nil {
		root = body
	}
	value := 1
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			inner := key
			inner.Literal = true
			out = measure(out, set, file, inner, x)
			return false
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
			value++
		case *ast.CaseClause:
			if x.List != nil {
				value++
			}
		case *ast.CommClause:
			if x.Comm != nil {
				value++
			}
		case *ast.BinaryExpr:
			if x.Op == token.LAND || x.Op == token.LOR {
				value++
			}
		}
		return true
	})
	if body != nil {
		out = append(out, Func{key, value, file, set.PositionFor(node.Pos(), false).Line})
	}
	return out
}
