package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestReviewTargets(t *testing.T) {
	const metric = module + "/cmd/impact"
	const store = module + "/internal/editing"
	const display = module + "/extensions/desktop"
	for _, tc := range []struct {
		targets     []string
		risk, focus string
	}{
		{nil, "full", "manual-scope-check"},
		{[]string{module}, "full", "all-domains"},
		{[]string{"./..."}, "full", "all-domains"},
		{[]string{module, metric}, "standard", "measurement-validity"},
		{[]string{metric, store, store}, "high", "ownership-and-persistence"},
		{[]string{display, metric}, "high", "accessible-status"},
		{[]string{module + "/private", display}, "full", "confirmation-and-recovery"},
		{[]string{store, "private"}, "full", "ownership-and-persistence"},
	} {
		p := reviewTargets(tc.targets)
		raw, _ := json.Marshal(p)
		if p.Risk != tc.risk || p.Required != [2]string{"Claude Code", "Gemini"} || !p.SyntheticOnly || !slices.Contains(p.Focus, tc.focus) || !slices.IsSorted(p.Focus) || len(slices.Compact(p.Focus)) != len(p.Focus) || strings.Contains(string(raw), "private") {
			t.Fatal(tc, p)
		}
	}
	pkgs := []pkg{{ImportPath: module}, {ImportPath: metric, GoFiles: []string{"x.go"}}, {ImportPath: display, Imports: []string{metric}}}
	if reviewTargets(selectTests(pkgs, []string{"cmd/impact/x.go"})).Risk != "high" {
		t.Fatal("dependent ignored")
	}
}
