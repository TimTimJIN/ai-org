package main

import (
	"ai-org/native/extensions/mcp"
	"context"
	"path/filepath"
)

func fixtureArgs(args []string) bool {
	if len(args) < 3 || args[0] != "--fixture" {
		return false
	}
	switch args[2] {
	case "show-draft", "bind-case":
		return len(args) == 5
	case "confirm-case", "publish":
		return len(args) == 6
	default:
		return len(args) == 3 && validCommand(args[2])
	}
}
func manage(ctx context.Context, s mcp.Store, args []string) (any, error) {
	if len(args) == 1 {
		return dispatch(ctx, s, args[0])
	}
	project, id := args[1], args[2]
	if project != "synthetic" {
		return nil, mcp.ErrDenied
	}
	s.Projects = map[string]bool{project: true}
	svc := mcp.CaseService{DB: s, Cases: filepath.Join(filepath.Dir(s.Path), "cases")}
	switch args[0] {
	case "publish":
		return svc.PublishLocal(ctx, project, id, args[3])
	case "show-draft":
		return svc.ShowDraft(ctx, project, id)
	case "confirm-case":
		return "case-" + id, svc.ConfirmLocal(ctx, project, id, args[3])
	case "bind-case":
		return id, svc.BindLocal(ctx, project, id)
	}
	return nil, mcp.ErrArguments
}
