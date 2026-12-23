package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// Use only the disposable repository. No remote exists or is contacted.
func checkReportRoutes(dir, tools, id string, put func(string, string), repo func(...string), run func(string, bool, ...string) []byte) {
	const tag = "v1.0.0"
	repo("tag", tag)
	repo("update-ref", "refs/remotes/origin/main", "HEAD")
	put("ai-org-home.txt", filepath.Join(dir, tag))
	const file = tag + "/.ai-org.json"
	put(file, string(read(filepath.Join(dir, "sample project", ".ai-org.json"))))
	base := "cases/" + id + "/outputs/"
	put(base+"phase1-board/board-000000001.json", `{"Revision":1,"Owner":"one","Items":[{"ID":"step"}]}`)
	const ledger = "phase1-codex-runs.jsonl"
	const start = `{"event":"start","case":"one","run_id":"one","at":"2026-01-01T00:00:00Z"}`
	put(base+ledger, start)
	tool := filepath.Join(tools, "phase-report.exe")
	args := []string{filepath.Join(dir, base), "one", "1", filepath.Join(dir, "report.watch"), "one"}
	expect := func(want string) {
		var r struct {
			Next    struct{ Action string }
			Release struct {
				ArchiveFiles int
				Push         string
			}
		}
		if json.Unmarshal(run(tool, true, args...), &r) != nil || r.Next.Action != want || r.Release.ArchiveFiles != 1 || r.Release.Push != "aligned" {
			panic("unexpected report state: " + r.Next.Action)
		}
	}
	put("report.watch", "healthy")
	expect("open_run")
	put(base+ledger, start+"\n"+`{"event":"end","case":"one","run_id":"one","at":"2026-01-01T00:00:01Z","result":"partial"}`)
	expect("implement")
	put("report.watch", "paused")
	expect("blocked")
	if html := string(run(tool, true, append([]string{"-html"}, args...)...)); !strings.Contains(strings.ToLower(html), "<html") || !strings.Contains(html, "監視停止中") || strings.Contains(html, "監視正常") {
		panic("missing blocked dashboard")
	}
	both := append([]string{"-both"}, args...)
	var pair struct{ ReportJSON, HTML string }
	var snapshot struct {
		Revision int
		Next     struct{ Action string }
		Release  struct{ Push string }
	}
	if json.Unmarshal(run(tool, true, both...), &pair) != nil ||
		!strings.HasSuffix(pair.ReportJSON, "\n") ||
		json.Unmarshal([]byte(pair.ReportJSON), &snapshot) != nil ||
		snapshot.Revision != 1 || snapshot.Next.Action != "blocked" || snapshot.Release.Push != "aligned" ||
		!strings.Contains(pair.HTML, "監視停止中") || strings.Contains(pair.HTML, "監視正常") {
		panic("inconsistent combined report")
	}
	reject := func(want string) {
		if string(run(tool, false, args...)) != want || string(run(tool, false, both...)) != want {
			panic("wrong report rejection: " + want)
		}
	}
	put(file, "changed")
	reject("cannot verify installed archive")
	put(file, string(read(filepath.Join(dir, "sample project", ".ai-org.json"))))
	put(base+"phase1-board/board-000000002.json", "damaged")
	reject("invalid or superseded board")
	fmt.Println("Isolated Git report checks passed 9")
}
