package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
)

var validCase = regexp.MustCompile("^case-[0-9a-f]{32}$")

const privateStatus = "Local STATUS text is private; current state and jobs are shown separately."

// CaseService binds the trusted local cases directory and per-project
// disclosure policy outside request JSON. Sharing is off by default.
type CaseService struct {
	DB          Store
	Cases       string
	ShareStatus map[string]bool
}

func (s CaseService) CallRead(ctx context.Context, p Principal, action string, raw []byte) (json.RawMessage, error) {
	key := ""
	switch action {
	case "list_cases":
	case "get_artifact":
		key = "artifact_id"
	case "get_progress", "list_artifacts":
		key = "case_id"
	default:
		return s.DB.CallRead(ctx, p, action, raw)
	}
	project, id, offset, e := readArguments(raw, key)
	if e != nil {
		return nil, e
	}
	if action == "get_artifact" {
		result, err := s.fetch(ctx, p, project, id, offset)
		return encodeResponse(ctx, s.DB, p, project, action, result, err)
	}
	target := id
	if !validCase.MatchString(id) {
		target = ""
	}
	result, e := auditedRead(ctx, s.DB, p, project, target, action, func(db connection) (any, error) {
		if action == "list_cases" {
			return s.list(ctx, db, project)
		}
		if target == "" {
			return nil, ErrUnavailable
		}
		if action == "list_artifacts" {
			return s.listArtifacts(ctx, db, project, target)
		}
		return s.progress(ctx, db, project, target)
	})
	return encodeResponse(ctx, s.DB, p, project, action, result, e)
}

func (s CaseService) list(ctx context.Context, db connection, project string) (any, error) {
	items := []map[string]string{}
	cat := catalog.Catalog{Cases: s.Cases}
	err := db.rows("SELECT case_id FROM cases WHERE project=? ORDER BY case_id LIMIT 200", func(b []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := string(b)
		if !validCase.MatchString(id) {
			return ErrStorage
		}
		task, e := cat.Read(id)
		if e != nil {
			return ErrStorage
		}
		items = append(items, map[string]string{"case_id": id, "title": task["title"].(string)})
		return nil
	}, project)
	return map[string]any{"cases": items}, err
}

const recentJobs = `SELECT json_object('id',id,'status',status,'updated',json(printf('%!.17g',updated)))
 FROM jobs WHERE project=? AND case_id=? ORDER BY created DESC LIMIT 20`

func (s CaseService) progress(ctx context.Context, db connection, project, id string) (any, error) {
	if _, err := db.one("SELECT 1 FROM cases WHERE project=? AND case_id=?", project, id); err != nil {
		return nil, err
	}
	task, e := (catalog.Catalog{Cases: s.Cases}).Read(id)
	if e != nil {
		return nil, ErrStorage
	}
	folder, e := casestore.Open(s.Cases, id)
	if e != nil {
		return nil, ErrStorage
	}
	defer folder.Close()
	view, e := editing.New(folder).View()
	var control struct {
		State     string
		Phase     string
		Request   *string `json:"request_id"`
		Direction string
	}
	if e != nil || json.Unmarshal(view, &control) != nil || control.State == "" || control.Phase == "" {
		return nil, ErrStorage
	}
	status, e := s.statusText(folder, id, project)
	if e != nil {
		return nil, e
	}
	if !s.ShareStatus[project] && !strings.HasPrefix(control.Direction, "[MCP project="+project+":") {
		control.Direction = ""
	}
	jobs := []json.RawMessage{}
	e = db.rows(recentJobs, func(row []byte) error {
		jobs = append(jobs, json.RawMessage(row))
		return ctx.Err()
	}, project, id)
	if e != nil {
		return nil, e
	}
	return map[string]any{"case_id": id, "title": task["title"], "state": control.State, "phase": control.Phase, "request_id": control.Request, "direction": control.Direction, "status": status, "jobs": jobs}, nil
}

func (s CaseService) statusText(folder *casestore.Store, id, project string) (string, error) {
	if !s.ShareStatus[project] {
		info, e := os.Lstat(filepath.Join(s.Cases, id, "STATUS.md"))
		if e == nil && !info.Mode().IsRegular() || e != nil && !os.IsNotExist(e) {
			return "", ErrStorage
		}
		return privateStatus, nil
	}
	b, e := folder.SourceText("STATUS.md")
	if e != nil || !utf8.Valid(b) {
		return "", ErrStorage
	}
	r := []rune(string(b))
	return string(r[:min(len(r), 16000)]), nil
}
