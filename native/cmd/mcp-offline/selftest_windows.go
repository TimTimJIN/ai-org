package main

import (
	"ai-org/native/extensions/mcp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
)

func create(ctx context.Context, command string, out, diagnostics io.Writer) int {
	dir, e := mcp.NewFixture(ctx)
	if e != nil || !synthetic(dir) {
		fmt.Fprintln(diagnostics, "ai-org MCP: fixture creation failed")
		return 1
	}
	result := map[string]any{"fixture": dir}
	if command == "self-test" {
		summary, e := exercise(ctx, dir)
		if e != nil {
			fmt.Fprintln(diagnostics, "ai-org MCP: self-test failed")
			return 1
		}
		result["audit"] = summary
	}
	if json.NewEncoder(out).Encode(result) != nil {
		return 1
	}
	return 0
}

// Only called with the private directory freshly created above. No input
// text, paths, profile configuration or model adapters from the environment.
func exercise(ctx context.Context, dir string) (mcp.AuditSummary, error) {
	const project = "synthetic"
	db := mcp.Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{project: true}}
	s := mcp.CaseService{DB: db, Cases: filepath.Join(dir, "cases")}
	writer := mcp.Principal{Subject: project, ClientID: "writer", Scopes: []string{"cases:write"}}
	draft, e := s.Register(ctx, writer, project, mcp.RegisterInput{Title: "合成試験", Objective: "確認", Key: "draft"})
	if e != nil {
		return mcp.AuditSummary{}, e
	}
	reg, e := s.Confirm(ctx, writer, project, draft.ID)
	if e != nil {
		return mcp.AuditSummary{}, e
	}
	if e = simulate(ctx, s, project, reg.CaseID); e != nil {
		return mcp.AuditSummary{}, e
	}
	if _, e = db.ArchiveWhileStopped(ctx); e != nil {
		return mcp.AuditSummary{}, e
	}
	jobs, e := db.InspectJobs(ctx)
	if e != nil || jobs.Checked != 1 || len(jobs.Issues) != 0 {
		return mcp.AuditSummary{}, mcp.ErrStorage
	}
	audit, e := db.VerifyAudit(ctx)
	if e != nil || audit.Events != 9 || audit.Segments != 1 {
		return mcp.AuditSummary{}, mcp.ErrStorage
	}
	return audit, nil
}

func simulate(ctx context.Context, s mcp.CaseService, project, id string) error {
	client := mcp.Principal{Subject: project, ClientID: "reader", Scopes: []string{"research:run"}}
	q := mcp.ResearchQueue{Service: s, Enabled: map[string]bool{"fixture": true}, Allowed: map[string]map[string]bool{project: {"fixture": true}}}
	job, e := q.Request(ctx, client, project, mcp.ResearchInput{Case: id, Profile: "fixture", Key: "report", Task: "sample"})
	if e != nil {
		return e
	}
	w := mcp.ResearchWorker{Queue: q, Clients: map[string]mcp.Principal{client.ClientID: client}}
	result, e := w.RunReportFixture(ctx, func(_ context.Context, task string, check func() error) ([]byte, error) {
		if task != "sample" {
			return nil, mcp.ErrStorage
		}
		return []byte("# 合成試験\n"), check()
	})
	if e != nil || result.ID != job.ID || result.Status != "completed" {
		return mcp.ErrStorage
	}
	return nil
}
