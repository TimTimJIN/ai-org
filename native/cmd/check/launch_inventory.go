package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Audit the Windows build graph, including shared packages. These are
// references to selected launch APIs, not proof of runtime reachability.
type routePackage struct {
	ImportPath, Dir, Export string
	Standard                bool
	GoFiles, CgoFiles       []string
}

func launchAPI(obj types.Object) (string, int) {
	if typ, ok := obj.(*types.TypeName); ok && typ.Pkg() != nil && typ.Pkg().Path() == "os/exec" && typ.Name() == "Cmd" {
		return "os/exec.Cmd", -1
	}
	fn, ok := obj.(*types.Func)
	if !ok || fn.Pkg() == nil {
		return "", -1
	}
	key := fn.Pkg().Path() + "." + fn.Name()
	switch key {
	case "os/exec.CommandContext":
		return key, 1
	case "os/exec.Command", "os.StartProcess", "syscall.StartProcess", "syscall.CreateProcess", "syscall.CreateProcessAsUser":
		return key, 0
	}
	return "", -1
}

func launchSites(pkg string, files []*ast.File, fs *token.FileSet, imp types.Importer) ([]string, error) {
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
	cfg := types.Config{Importer: imp}
	if _, err := cfg.Check(pkg, fs, files, info); err != nil {
		return nil, err
	}
	// Only a direct call with a compile-time Git target can count as Git.
	git := map[*ast.Ident]bool{}
	for _, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var id *ast.Ident
			switch f := ast.Unparen(call.Fun).(type) {
			case *ast.SelectorExpr:
				id = f.Sel
			case *ast.Ident:
				id = f
			}
			_, i := launchAPI(info.Uses[id])
			if i >= 0 && i < len(call.Args) {
				v := info.Types[call.Args[i]].Value
				if v != nil && v.Kind() == constant.String && constant.StringVal(v) == "git" {
					git[id] = true
				}
			}
			return true
		})
	}
	var sites []string
	for id, obj := range info.Uses {
		api, _ := launchAPI(obj)
		if api == "" {
			continue
		}
		target := "dynamic"
		if git[id] {
			target = "git"
		}
		file := filepath.Base(fs.PositionFor(id.Pos(), false).Filename)
		sites = append(sites, pkg+"/"+file+" "+api+" "+target)
	}
	slices.Sort(sites)
	return sites, nil
}

func auditLaunches(tools []string) error {
	args := []string{"list", "-deps", "-export", "-json=ImportPath,Dir,Export,Standard,GoFiles,CgoFiles"}
	for _, tool := range tools {
		args = append(args, "./cmd/"+tool)
	}
	raw, err := exec.Command("go", args...).Output()
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	exports := map[string]string{}
	var local []routePackage
	for {
		var p routePackage
		err := dec.Decode(&p)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		exports[p.ImportPath] = p.Export
		if p.Standard {
			continue
		}
		if !strings.HasPrefix(p.ImportPath, "ai-org/native/") || len(p.CgoFiles) > 0 {
			return fmt.Errorf("unreviewed route dependency: %s", p.ImportPath)
		}
		local = append(local, p)
	}
	for _, tool := range tools {
		if exports["ai-org/native/cmd/"+tool] == "" {
			return fmt.Errorf("missing route %s", tool)
		}
	}
	fs := token.NewFileSet()
	imp := importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	var got []string
	for _, p := range local {
		var files []*ast.File
		for _, name := range p.GoFiles {
			f, e := parser.ParseFile(fs, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
			if e != nil {
				return e
			}
			files = append(files, f)
		}
		sites, e := launchSites(strings.TrimPrefix(p.ImportPath, "ai-org/native/"), files, fs, imp)
		if e != nil {
			return e
		}
		got = append(got, sites...)
	}
	slices.Sort(got)
	want := []string{
		// Opens the enrolment page in the default browser, by a fixed Windows program.
		"cmd/ai-org/mcp_windows.go os/exec.Command dynamic",
		// Runs the built-in screen script with Windows PowerShell; no Python.
		"cmd/ai-org/mcp_windows.go os/exec.CommandContext dynamic",
		"cmd/forward/finish_windows.go os/exec.Command dynamic",
		"cmd/forward/finish_windows.go os/exec.Command dynamic",
		"cmd/forward/guard_windows.go os/exec.Command dynamic",
		"cmd/forward/main_windows.go os/exec.Command dynamic",
		"cmd/phase-report/installation.go os/exec.Command git",
		"cmd/phase-report/main.go os/exec.Command git",
		// Chat Relay reads UI Automation through its embedded script and the system PowerShell host.
		"extensions/chatrelay/native_windows.go os/exec.CommandContext dynamic",
		"extensions/dev/binding_windows.go os/exec.CommandContext git",
		"extensions/dev/job_windows.go syscall.CreateProcess dynamic",
		"extensions/dev/launch_windows.go os/exec.CommandContext git",
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("review route launch sites: %v", got)
	}
	fmt.Printf("Route launch inventory: %d tools, %d local packages, %d references (4 Git, 1 dynamic job, 1 dynamic launcher, 1 guard, 1 finish, 1 routine, 1 browser, 1 screen, 1 read-only chat probe)\n", len(tools), len(local), len(got))
	return nil
}
