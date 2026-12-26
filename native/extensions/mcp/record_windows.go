package mcp

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"time"
)

const insertSQL = `INSERT INTO audit(seq,at,actor,project,action,target,outcome,previous,hash)
 VALUES(?,CAST(? AS REAL),?,?,?,?,?,?,?)`

// Only fixed event types and validated identifiers reach the journal.
// Never log arguments, arbitrary errors, result text or caller-supplied tokens.
func (s Store) recordLookup(ctx context.Context, p Principal, project, action, id, outcome string) error {
	switch action {
	case "get_job", "get_registration", "get_artifact", "confirm_case":
		if !jobID.MatchString(id) {
			id = ""
		}
	case "list_cases", "register_case":
		id = ""
	case "get_progress", "list_artifacts", "pause_case", "resume_case", "request_research", "request_pc_task", "propose_pc_task":
		if !validCase.MatchString(id) {
			id = ""
		}
	default:
		return ErrUnavailable
	}
	if outcome != "attempt" && outcome != "ok" && outcome != "failed" {
		return ErrUnavailable
	}
	if !s.actionAllowed(p, project, action) {
		p.ClientID, project, action, id, outcome = "unauthorized", "", "acl", "", "denied"
	}
	return s.changeJournal(ctx, func(db connection, root *os.Root) error {
		now := time.Now()
		return appendEvent(ctx, db, root, auditEvent{At: float64(now.Unix()) + float64(now.Nanosecond())/1e9, Actor: p.ClientID, Project: project, Action: action, Target: id, Outcome: outcome})
	})
}
func appendEvent(ctx context.Context, db connection, root *os.Root, e auditEvent) error {
	summary, n, err := db.mark.history(ctx, db, root)
	if err != nil {
		return err
	}
	if n >= rotateAfter {
		if e := rotate(ctx, db, root, summary); e != nil {
			return e
		}
	}
	e.Seq = summary.Events + 1
	e.Previous = summary.Head
	e.Hash = e.proof()
	if err := db.rows(insertSQL, nil, strconv.FormatInt(e.Seq, 10), strconv.FormatFloat(e.At, 'f', -1, 64),
		e.Actor, e.Project, e.Action, e.Target, e.Outcome, e.Previous, e.Hash); err != nil {
		return err
	}
	// A trigger could suppress or modify the insert. Confirm the complete stored row.
	b, err := db.one("SELECT json_object('seq',seq,'at',json(printf('%!.17g',at)),'actor',actor,'project',project,'action',action,'target',target,'outcome',outcome,'previous',previous,'hash',hash) FROM audit ORDER BY seq DESC LIMIT 1")
	var got auditEvent
	if err != nil || json.Unmarshal(b, &got) != nil || got != e {
		return ErrAudit
	}
	db.mark.wrote(e, summary.Segments, n+1)
	return ctx.Err()
}

// AuditedJob is for an isolated writable migration copy only. The read result
// is never returned if audit persistence fails. No production route calls it.
func (s Store) AuditedJob(ctx context.Context, p Principal, project, id string) (Job, error) {
	return audited(ctx, s, p, project, id, "get_job", query, decodeJob)
}

func (s Store) AuditedRegistration(ctx context.Context, p Principal, project, id string) (Registration, error) {
	return audited(ctx, s, p, project, id, "get_registration", registration, decodeRegistration)
}

func audited[T any](ctx context.Context, s Store, p Principal, project, id, action, statement string, decode func([]byte, string) (T, error)) (T, error) {
	target := id
	if !jobID.MatchString(id) {
		target = ""
	}
	return auditedRead(ctx, s, p, project, target, action, func(db connection) (T, error) {
		var zero T
		if target == "" {
			return zero, ErrUnavailable
		}
		raw, err := db.one(statement, project, target)
		if err != nil {
			return zero, err
		}
		return decode(raw, target)
	})
}
func auditedRead[T any](ctx context.Context, s Store, p Principal, project, id, action string, lookup func(connection) (T, error)) (T, error) {
	var zero T
	if err := s.recordLookup(ctx, p, project, action, id, "attempt"); err != nil {
		return zero, err
	}
	if !s.actionAllowed(p, project, action) {
		return zero, ErrUnavailable
	}
	return finishRead(ctx, s, p, project, id, action, lookup)
}
func finishRead[T any](ctx context.Context, s Store, p Principal, project, id, action string, lookup func(connection) (T, error)) (T, error) {
	var zero T
	var result T
	var readErr error
	// Keep the read and outcome in one reserved snapshot. The preceding
	// attempt remains durable if this transaction fails or is interrupted.
	err := s.changeJournal(ctx, func(db connection, root *os.Root) error {
		result, readErr = lookup(db)
		outcome := "ok"
		if readErr != nil {
			outcome = "failed"
		}
		now := time.Now()
		return appendEvent(ctx, db, root, auditEvent{At: float64(now.Unix()) + float64(now.Nanosecond())/1e9, Actor: p.ClientID, Project: project, Action: action, Target: id, Outcome: outcome})
	})
	if err != nil {
		return zero, err
	}
	if readErr != nil {
		return zero, readErr
	}
	return result, nil
}
