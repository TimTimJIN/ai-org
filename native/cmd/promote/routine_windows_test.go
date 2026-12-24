package main

import (
	"strings"
	"testing"
)

func TestRoutineScope(t *testing.T) {
	for _, s := range []string{"README.md", "docs/guide.md", "native/cmd/phase-report/report.go", "native/cmd/impact/sample_test.go"} {
		if !ordinary("STATUS.md\x00" + s + "\x00") {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"", "docs/../outside.md", "extensions/mcp/server.py", "native/cmd/promote/main.go", "hub/claims.py", "native/cmd/impact/x.cmd", "extensions/dev/current.py", "AGENTS.md"} {
		if ordinary("STATUS.md\x00" + s + "\x00") {
			t.Fatal(s)
		}
	}
}
func TestRoutineEvidence(t *testing.T) {
	r := synthetic(t)
	r.Tests = true
	r.Claude = true
	r.Gemini = true
	zero, one := 0, 1
	a := evidence{r.To, r, r.Revision, r.Revision, r.Revision, &zero, true}
	if !a.ready(r.Data, r.Base) {
		t.Fatal("valid")
	}
	for i := 0; i < 10; i++ {
		v := a
		switch i {
		case 9:
			v.AuthorizedTag = "v3.0.0"
		case 0:
			v.OpenMajor = nil
		case 1:
			v.OpenMajor = &one
		case 2:
			v.RoutineOnly = false
		case 3:
			v.Tested = ""
		case 4:
			v.GeminiReviewed = strings.Repeat("2", 40)
		case 5:
			v.ClaudeReviewed = ""
		case 6:
			v.Release.Tests = false
		case 7:
			v.Release.Base = r.Data
		case 8:
			v.Release.Data = r.Base
		}
		if v.ready(r.Data, r.Base) {
			t.Fatal(i)
		}
	}
}
