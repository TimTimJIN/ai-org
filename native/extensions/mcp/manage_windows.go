package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

type DraftReview struct {
	Draft        map[string]string `json:"draft"`
	AcceptDigest string            `json:"accept_digest"`
}

func draftFingerprint(d map[string]string) string {
	text := `{"acceptance": ` + legacyString(d["acceptance"]) + `, "objective": ` + legacyString(d["objective"]) + `, "title": ` + legacyString(d["title"]) + `}`
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
func (s CaseService) review(db connection, project, id string) (DraftReview, error) {
	if !s.DB.Projects[project] || !projectID.MatchString(project) || !jobID.MatchString(id) {
		return DraftReview{}, ErrDenied
	}
	if _, e := db.one(`SELECT 'own' FROM requests WHERE json_extract(result,'$.draft_id')=?
 GROUP BY json_extract(result,'$.draft_id') HAVING count(project)=count(*) AND min(project)=? AND max(project)=?`, id, project, project); e != nil {
		return DraftReview{}, ErrDenied
	}
	raw, e := casestore.ReadDraft(s.Cases, id)
	if e != nil {
		return DraftReview{}, ErrOperation
	}
	d, e := catalog.ParseDraft(raw)
	if e != nil {
		return DraftReview{}, ErrOperation
	}
	return DraftReview{d, draftFingerprint(d)}, nil
}
func (s CaseService) ShowDraft(ctx context.Context, project, id string) (DraftReview, error) {
	var r DraftReview
	err := withDB(s.DB.Path, readOnly, func(db connection) error {
		return db.transaction(false, func() error {
			var e error
			r, e = s.review(db, project, id)
			if e != nil {
				return e
			}
			return ctx.Err()
		})
	})
	if err != nil {
		return DraftReview{}, err
	}
	return r, nil
}
func (s CaseService) ConfirmLocal(ctx context.Context, project, id, digest string) error {
	return s.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		r, e := s.review(db, project, id)
		if e != nil || r.AcceptDigest != digest {
			return ErrDenied
		}
		caseID := "case-" + id
		if e = ensureOwner(db, project, caseID); e != nil {
			return e
		}
		cat := catalog.Catalog{Cases: s.Cases}
		if _, e = os.Lstat(filepath.Join(s.Cases, caseID)); os.IsNotExist(e) {
			if _, e = cat.CreateReviewed(id, r.Draft); e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
		if e = matchPublished(cat, caseID, r.Draft); e != nil {
			return e
		}
		return bindLocal(ctx, db, root, project, caseID, "case.confirm")
	})
}
func ensureOwner(db connection, project, id string) error {
	owner, e := db.one("SELECT project FROM cases WHERE case_id=?", id)
	if e == ErrUnavailable || e == nil && string(owner) == project {
		return nil
	}
	return ErrDenied
}
func (s CaseService) BindLocal(ctx context.Context, project, id string) error {
	if !s.DB.Projects[project] || !projectID.MatchString(project) || !validCase.MatchString(id) {
		return ErrDenied
	}
	return s.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		cat := catalog.Catalog{Cases: s.Cases}
		if _, e := cat.Read(id); e != nil {
			return e
		}
		if e := ensureOwner(db, project, id); e != nil {
			return e
		}
		if e := expectNone(db, "SELECT 1 FROM requests WHERE json_extract(result,'$.draft_id')=? AND project IS NOT ?", id[5:], project); e != nil {
			return ErrDenied
		}
		return bindLocal(ctx, db, root, project, id, "case.bind")
	})
}
func bindLocal(ctx context.Context, db connection, root *os.Root, project, id, action string) error {
	if e := db.rows("INSERT OR IGNORE INTO cases VALUES(?,?)", nil, id, project); e != nil {
		return e
	}
	if _, e := db.one("SELECT 1 FROM cases WHERE case_id=? AND project=?", id, project); e != nil {
		return ErrOperation
	}
	return appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: "local-operator", Project: project, Action: action, Target: id, Outcome: "ok"})
}
