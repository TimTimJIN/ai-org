package main

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

func TestLaunchSites(t *testing.T) {
	imp := importer.Default()
	const prefix = "sample/unit.go "
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"alias", `import run "os/exec"; var _=run.Command("g"+"it")`, []string{prefix + "os/exec.Command git"}},
		{"dot", `import . "os/exec"; var _=(Command)("other")`, []string{prefix + "os/exec.Command dynamic"}},
		{"context", `import "os/exec"; var _=exec.CommandContext(nil,"git")`, []string{prefix + "os/exec.CommandContext git"}},
		{"indirect", `import "os/exec"; var f=exec.Command; var _=f("git")`, []string{prefix + "os/exec.Command dynamic"}},
		{"variable", `import "os/exec"; var exe="git"; var _=exec.Command(exe)`, []string{prefix + "os/exec.Command dynamic"}},
		{"manual", `import "os/exec"; var _=exec.Cmd{Path:"other"}`, []string{prefix + "os/exec.Cmd dynamic"}},
		{"process", `import "os"; var _=os.StartProcess`, []string{prefix + "os.StartProcess dynamic"}},
		{"shadow", `type local struct{};func(local)Command(s string){};func f(){var exec local;exec.Command("git")}`, nil},
		{"multiple", `import "os/exec";var _=exec.Command("git");var _=exec.Command("git")`, []string{prefix + "os/exec.Command git", prefix + "os/exec.Command git"}},
		{"unknown", `var _=missing.Command("git")`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := token.NewFileSet()
			f, e := parser.ParseFile(fs, "unit.go", "package sample;"+tc.src, parser.SkipObjectResolution)
			if e != nil {
				t.Fatal(e)
			}
			got, e := launchSites("sample", []*ast.File{f}, fs, imp)
			if (e != nil) != (tc.name == "unknown") || !slices.Equal(got, tc.want) {
				t.Fatal(got, e)
			}
		})
	}
}
