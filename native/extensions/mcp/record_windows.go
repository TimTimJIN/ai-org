package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const insertSQL = `INSERT INTO audit(seq,at,actor,project,action,target,outcome,previous,hash)
 VALUES(?,CAST(? AS REAL),?,?,?,?,?,?,?)`

// Only fixed event types and validated identifiers reach the journal.
// Never log arguments, arbitrary errors, result text or caller-supplied tokens.
func (s Store) recordLookup(ctx context.Context, p Principal, project, action, id, outcome string) error {
	if action != "get_job" && action != "get_registration" {
		return ErrUnavailable
	}
	if outcome != "attempt" && outcome != "ok" && outcome != "failed" {
		return ErrUnavailable
	}
	if !s.readAllowed(p, project, id) {
		p.ClientID, project, action, id, outcome = "unauthorized", "", "acl", "", "denied"
	} else if !projectID.MatchString(p.ClientID) {
		return ErrUnavailable
	}
	root, err := os.OpenRoot(filepath.Dir(s.Path))
	if err != nil {
		return ErrStorage
	}
	defer root.Close()
	return withDB(s.Path, readWrite, func(db connection) error {
		return db.transaction(true, func() error {
			summary, n, err := history(ctx, db, root)
			if err != nil {
				return err
			}
			if n >= rotateAfter {
				if e := rotate(ctx, db, root, summary); e != nil {
					return e
				}
			}
			now := time.Now()
			at := float64(now.Unix()) + float64(now.Nanosecond())/1e9
			e := auditEvent{Seq: summary.Events + 1, At: at, Actor: p.ClientID, Project: project, Action: action, Target: id, Outcome: outcome, Previous: summary.Head}
			e.Hash = e.proof()
			if err := db.rows(insertSQL, nil, strconv.FormatInt(e.Seq, 10), strconv.FormatFloat(at, 'f', -1, 64),
				e.Actor, e.Project, e.Action, e.Target, e.Outcome, e.Previous, e.Hash); err != nil {
				return err
			}
			// A trigger could suppress or modify the insert. Confirm the complete stored row.
			b, err := db.one("SELECT json_object('seq',seq,'at',json(printf('%!.17g',at)),'actor',actor,'project',project,'action',action,'target',target,'outcome',outcome,'previous',previous,'hash',hash) FROM audit ORDER BY seq DESC LIMIT 1")
			var got auditEvent
			if err != nil || json.Unmarshal(b, &got) != nil || got != e {
				return ErrAudit
			}
			return ctx.Err()
		})
	})
}

// AuditedJob is for an isolated writable migration copy only. The read result
// is never returned if audit persistence fails. No production route calls it.
func (s Store) AuditedJob(ctx context.Context, p Principal, project, id string) (Job, error) {
	return audited(ctx, s, p, project, id, "get_job", s.GetJob)
}

func (s Store) AuditedRegistration(ctx context.Context, p Principal, project, id string) (Registration, error) {
	return audited(ctx, s, p, project, id, "get_registration", s.GetRegistration)
}

func audited[T any](ctx context.Context, s Store, p Principal, project, id, action string, read func(context.Context, Principal, string, string) (T, error)) (T, error) {
	var zero T
	if err := s.recordLookup(ctx, p, project, action, id, "attempt"); err != nil {
		return zero, err
	}
	if !s.readAllowed(p, project, id) {
		return zero, ErrUnavailable
	}
	j, err := read(ctx, p, project, id)
	outcome := "ok"
	if err != nil {
		outcome = "failed"
	}
	if e := s.recordLookup(ctx, p, project, action, id, outcome); e != nil {
		return zero, e
	}
	return j, err
}
