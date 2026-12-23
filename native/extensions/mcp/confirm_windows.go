package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"context"
	"errors"
	"os"
	"path/filepath"
)

// Confirm only binds a draft previously registered by the same project.
// Publication survives a DB rollback, so a retry checks the published task.
func (s CaseService) Confirm(ctx context.Context, p Principal, project, id string) (Registration, error) {
	target := id
	if !jobID.MatchString(id) {
		target = ""
	}
	return intake(ctx, s, p, project, "confirm_case", target, func(db connection) (Registration, error) {
		if target == "" {
			return Registration{}, ErrOperation
		}
		return s.confirmOnce(db, project, p.ClientID, id)
	})
}

func (s CaseService) confirmOnce(db connection, project, actor, id string) (Registration, error) {
	caseID := "case-" + id
	if _, err := db.one(`SELECT 'own' FROM requests WHERE json_extract(result,'$.draft_id')=?
 GROUP BY json_extract(result,'$.draft_id') HAVING count(project)=count(*) AND min(project)=? AND max(project)=?`, id, project, project); err != nil {
		return Registration{}, err
	}
	owner, err := db.one("SELECT project FROM cases WHERE case_id=?", caseID)
	cat := catalog.Catalog{Cases: s.Cases}
	switch {
	case err == ErrUnavailable:
		if e := publishRegistered(cat, id, "MCP "+project+" ("+actor+")"); e != nil {
			return Registration{}, e
		}
		if e := db.rows("INSERT INTO cases(case_id,project) VALUES(?,?)", nil, caseID, project); e != nil {
			return Registration{}, e
		}
	case err != nil || string(owner) != project:
		return Registration{}, ErrDenied
	default:
		if _, e := cat.Read(caseID); e != nil {
			return Registration{}, e
		}
	}
	owner, err = db.one("SELECT project FROM cases WHERE case_id=?", caseID)
	if err != nil || string(owner) != project {
		return Registration{}, ErrOperation
	}
	return Registration{id, caseID, "confirmed"}, nil
}

func publishRegistered(cat catalog.Catalog, id, agent string) error {
	caseID := "case-" + id
	raw, e := casestore.ReadDraft(cat.Cases, id)
	if e != nil {
		return e
	}
	fields, e := catalog.ParseDraft(raw)
	if e != nil {
		return e
	}
	if _, e = os.Lstat(filepath.Join(cat.Cases, caseID)); errors.Is(e, os.ErrNotExist) {
		// A simultaneous local confirmation may win the no-replace rename.
		if _, e = cat.ConfirmVia(id, agent, "codex-implements", true, "mcp confirm_case"); e != nil {
			if _, statErr := os.Lstat(filepath.Join(cat.Cases, caseID)); statErr != nil {
				return e
			}
		}
	} else if e != nil {
		return e
	}
	return matchPublished(cat, caseID, fields)
}
func matchPublished(cat catalog.Catalog, caseID string, fields map[string]string) error {
	task, e := cat.Read(caseID)
	if e != nil {
		return e
	}
	for key, value := range fields {
		if task[key] != value {
			return ErrOperation
		}
	}
	return nil
}
