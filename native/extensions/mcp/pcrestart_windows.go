package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const interruptedPC = `SELECT json_object('id',id,'case',case_id,'project',project,'profile',profile)
 FROM jobs WHERE status='running' AND substr(profile,1,3)='pc:' ORDER BY id LIMIT 1001`

// restartPCFixtures reconciles an isolated, stopped instance. Never release a
// case claim or rerun a desktop action. Keep terminal markers for inspection.
func (s CaseService) restartPCFixtures(ctx context.Context) (int, error) {
	if !fixtureRoot(filepath.Dir(s.DB.Path)) || !fixtureRoot(filepath.Dir(s.Cases)) {
		return 0, ErrStorage
	}
	count := 0
	e := s.DB.whileStopped(func() error {
		return s.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
			var jobs []workerJob
			if e := db.rows(interruptedPC, func(b []byte) error {
				var j workerJob
				if len(jobs) >= 1000 || json.Unmarshal(b, &j) != nil || !jobID.MatchString(j.ID) || !validCase.MatchString(j.Case) || !projectID.MatchString(j.Project) || !s.DB.Projects[j.Project] {
					return ErrStorage
				}
				jobs = append(jobs, j)
				return ctx.Err()
			}); e != nil {
				return e
			}
			for _, j := range jobs {
				if e := s.reconcilePC(ctx, db, root, j); e != nil {
					return e
				}
				count++
			}
			return nil
		})
	})
	if e != nil {
		return 0, e
	}
	return count, nil
}

func (s CaseService) reconcilePC(ctx context.Context, db connection, root *os.Root, j workerJob) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	op := strings.TrimPrefix(j.Profile, "pc:")
	suffix := map[string]string{"codex": "md", "claude_code": "md", "research": "md", "claude_app": "md", "gemini_app": "md", "browser": "txt", "excel": "xlsx", "powerpoint": "pptx"}[op]
	if suffix == "" {
		return ErrStorage
	}
	record, e := terminalRecord(root, j.ID)
	if e != nil {
		return e
	}
	if record.Status == "completed" || record.Status == "completed_cleanup_required" {
		if e = s.verifyPCOutput(db, j, op+"-"+j.ID+"."+suffix); e != nil {
			return e
		}
	}
	if e = moveJob(db, j.ID, "running", record.Status, record.Detail, true); e != nil {
		return e
	}
	return workerEvent(ctx, db, root, j, "job.restart", record.Status)
}

func (s CaseService) verifyPCOutput(db connection, j workerJob, name string) error {
	id, e := db.one(byFilename, j.Project, j.Case, name)
	if e != nil || !jobID.Match(id) {
		return ErrStorage
	}
	raw, e := db.one(artifactRow, j.Project, string(id))
	var meta published
	if e != nil || json.Unmarshal(raw, &meta) != nil || meta.Case != j.Case || meta.Name != name || meta.Size <= 0 {
		return ErrStorage
	}
	_, e = s.loadOutput(meta)
	return e
}
