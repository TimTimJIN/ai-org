package mcp

import (
	"context"
	"os"
	"strconv"
	"time"
)

// RevokeFamily operates on a private migration copy for a verified client.
// Unknown or already removed records do not reveal whether a family existed.
func (a OfflineAccess) RevokeFamily(ctx context.Context, client, token string) error {
	cfg, ok := a.Clients[client]
	if !ok || !projectID.MatchString(client) || !projectID.MatchString(cfg.Project) || !a.DB.Projects[cfg.Project] || len(token) == 0 || len(token) > 512 {
		return ErrArguments
	}
	return a.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		raw, e := db.one("SELECT data FROM oauth WHERE client=? AND proof=? AND kind IN ('access','refresh','used_refresh')", client, accessProof(token))
		if e == ErrUnavailable {
			return nil
		}
		if e != nil || !validRecord(raw) {
			return ErrStorage
		}
		f := object(raw)
		family := f.str("family")
		if !jobID.MatchString(family) || f.str("client_id") != client || f.str("subject") != cfg.Project || f.str("resource") != a.Resource {
			return ErrStorage
		}
		if e := removeFamily(db, client, family); e != nil {
			return e
		}
		return appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: client, Project: cfg.Project, Action: "oauth.revoke", Outcome: "ok"})
	})
}
func journalTime() float64 {
	t := time.Now()
	return float64(t.Unix()) + float64(t.Nanosecond())/1e9
}
func removeFamily(db connection, client, family string) error {
	const filter = " WHERE client=? AND json_extract(data,'$.family')=?"
	if e := db.rows("DELETE FROM oauth"+filter, nil, client, family); e != nil {
		return e
	}
	return expectNone(db, "SELECT 1 FROM oauth"+filter, client, family)
}
func expectNone(db connection, query string, args ...string) error {
	if _, e := db.one(query, args...); e != ErrUnavailable {
		return ErrStorage
	}
	return nil
}

// RevokeClient is a local maintenance operation. Never dispatch it as an MCP tool.
// The journal, queue cancellation, and removal of job authority commit together.
func (a OfflineAccess) RevokeClient(ctx context.Context, client string) error {
	if !projectID.MatchString(client) {
		return ErrArguments
	}
	return a.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		now := journalTime()
		if e := db.rows("DELETE FROM oauth WHERE client=?", nil, client); e != nil {
			return e
		}
		if e := cancelClientJobs(db, client, strconv.FormatFloat(now, 'f', -1, 64)); e != nil {
			return e
		}
		if e := expectNone(db, "SELECT 1 FROM oauth WHERE client=? UNION ALL SELECT 1 FROM job_authority WHERE client=?", client, client); e != nil {
			return e
		}
		return appendEvent(ctx, db, root, auditEvent{At: now, Actor: "local-operator", Action: "oauth.revoke_client", Target: client, Outcome: "ok"})
	})
}
func cancelClientJobs(db connection, client, stamp string) error {
	const queued = " WHERE status='queued' AND id IN (SELECT id FROM job_authority WHERE client=?)"
	if e := db.rows("UPDATE jobs SET status='cancelled',task='',detail='Client revoked',updated=CAST(? AS REAL)"+queued, nil, stamp, client); e != nil {
		return e
	}
	if e := expectNone(db, "SELECT 1 FROM jobs"+queued, client); e != nil {
		return e
	}
	return db.rows("DELETE FROM job_authority WHERE client=?", nil, client)
}
