package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type BindingIssue struct {
	Project string `json:"project"`
	Draft   string `json:"draft_id"`
	State   string `json:"state"`
}
type BindingReport struct {
	Bound   int            `json:"bound"`
	Pending int            `json:"pending"`
	Issues  []BindingIssue `json:"issues"`
}

// Report ambiguous registrations separately. Never suggest a retry if a second
// project also claims the draft or if an existing binding disagrees.
const bindingRows = `WITH drafts AS (
 SELECT DISTINCT project,json_extract(result,'$.draft_id') AS id FROM requests
 WHERE json_type(result,'$.draft_id') IS NOT NULL
), counts AS (SELECT id,count(*) AS n FROM drafts GROUP BY id)
SELECT json_object('project',d.project,'draft_id',d.id,'state',
 CASE WHEN counts.n<>1 THEN 'review'
 WHEN c.case_id IS NULL THEN 'unbound'
 WHEN c.project=d.project THEN 'bound' ELSE 'review' END)
FROM drafts d JOIN counts ON counts.id IS d.id
LEFT JOIN cases c ON c.case_id='case-'||d.id
ORDER BY d.project,d.id LIMIT 10001`

// CheckBindings only inspects an isolated snapshot. It never publishes or
// repairs a case. An operator must revalidate any finding before acting.
func (s Store) CheckBindings(ctx context.Context) (BindingReport, error) {
	dir := filepath.Dir(s.Path)
	root, e := os.OpenRoot(dir)
	if e != nil {
		return BindingReport{}, ErrStorage
	}
	defer root.Close()
	report := BindingReport{Issues: []BindingIssue{}}
	cat := catalog.Catalog{Cases: filepath.Join(dir, "cases")}
	e = withDB(s.Path, readOnly, func(db connection) error {
		return db.transaction(false, func() error {
			if _, _, err := history(ctx, db, root); err != nil {
				return err
			}
			return db.rows(bindingRows, func(b []byte) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return report.inspect(cat, b)
			})
		})
	})
	if e != nil {
		return BindingReport{}, e
	}
	return report, nil
}
func (r *BindingReport) inspect(cat catalog.Catalog, b []byte) error {
	var item BindingIssue
	if json.Unmarshal(b, &item) != nil || !projectID.MatchString(item.Project) || !jobID.MatchString(item.Draft) || r.Pending+r.Bound+len(r.Issues) >= 10000 {
		return ErrStorage
	}
	switch item.State {
	case "bound":
		if _, e := cat.Read("case-" + item.Draft); e == nil {
			r.Bound++
			return nil
		}
		item.State = "review"
	case "unbound":
		item.State = unboundState(cat, item.Draft)
		if item.State == "pending" {
			r.Pending++
			return nil
		}
	case "review":
	default:
		return ErrStorage
	}
	r.Issues = append(r.Issues, item)
	return nil
}
func unboundState(cat catalog.Catalog, id string) string {
	raw, e := casestore.ReadDraft(cat.Cases, id)
	if e != nil {
		return "review"
	}
	fields, e := catalog.ParseDraft(raw)
	if e != nil {
		return "review"
	}
	caseID := "case-" + id
	if _, e = os.Lstat(filepath.Join(cat.Cases, caseID)); errors.Is(e, os.ErrNotExist) {
		return "pending"
	}
	if e != nil || matchPublished(cat, caseID, fields) != nil {
		return "review"
	}
	return "published_unbound"
}
