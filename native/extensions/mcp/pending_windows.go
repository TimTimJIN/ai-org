package mcp

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
)

type PendingConnection struct {
	Request  string   `json:"request"`
	Client   string   `json:"client"`
	Project  string   `json:"project"`
	Scopes   []string `json:"scopes"`
	Redirect string   `json:"redirect_uri"`
	Expires  float64  `json:"expires"`
	Status   string   `json:"status"`
}
type PendingRegistration struct {
	Project string `json:"project"`
	Receipt
}
type PendingReport struct {
	Connections   []PendingConnection   `json:"connections"`
	Registrations []PendingRegistration `json:"registrations"`
}

var requestDigest = regexp.MustCompile("^[0-9a-f]{64}$")

// Pending returns a consistent local snapshot. Registration receipts persist
// after confirmation; use CheckBindings to distinguish pending and bound cases.
func (s Store) Pending(ctx context.Context) (PendingReport, error) {
	report := PendingReport{[]PendingConnection{}, []PendingRegistration{}}
	e := withDB(s.Path, readOnly, func(db connection) error {
		return db.transaction(false, func() error {
			if e := ctx.Err(); e != nil {
				return e
			}
			now := journalTime()
			if e := db.rows(pendingConnections, func(b []byte) error {
				if len(report.Connections) >= 100 {
					return ErrStorage
				}
				r, e := connectionSummary(b, now)
				if e != nil {
					return e
				}
				report.Connections = append(report.Connections, r)
				return ctx.Err()
			}, stampTime(now)); e != nil {
				return e
			}
			return db.rows(pendingRegistrations, func(b []byte) error {
				if len(report.Registrations) >= 10000 {
					return ErrStorage
				}
				r, e := registrationSummary(b)
				if e != nil {
					return e
				}
				report.Registrations = append(report.Registrations, r)
				return ctx.Err()
			})
		})
	})
	if e != nil {
		return PendingReport{}, e
	}
	return report, nil
}

const pendingConnections = `SELECT json_object('request',proof,'client',client,'data',data,'expires',json(printf('%!.17g',expires)))
 FROM oauth WHERE kind='pending' AND expires>CAST(? AS REAL) ORDER BY expires,proof LIMIT 101`
const pendingRegistrations = `SELECT json_object('project',project,'result',result) FROM requests
 WHERE json_type(result,'$.draft_id') IS NOT NULL ORDER BY project,key LIMIT 10001`

func connectionSummary(raw []byte, now float64) (PendingConnection, error) {
	var result PendingConnection
	if !validRecord(raw) {
		return result, ErrStorage
	}
	row := object(raw)
	result.Request = row.str("request")
	result.Client = row.str("client")
	data := []byte(row.str("data"))
	exp, e := strconv.ParseFloat(string(row["expires"]), 64)
	if e != nil || exp <= now || !validRecord(data) || !requestDigest.MatchString(result.Request) || !projectID.MatchString(result.Client) {
		return PendingConnection{}, ErrStorage
	}
	result.Expires = exp
	f := object(data)
	result.Project = f.str("project")
	result.Redirect = f.str("redirect_uri")
	result.Status = f.str("status")
	if !result.valid() || json.Unmarshal(f["scopes"], &result.Scopes) != nil || len(result.Scopes) == 0 {
		return PendingConnection{}, ErrStorage
	}
	return result, nil
}
func (r PendingConnection) valid() bool {
	u, e := url.Parse(r.Redirect)
	if e != nil || u.Host == "" || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return false
	}
	return projectID.MatchString(r.Project) && (r.Status == "approved" || r.Status == "pending")
}
func registrationSummary(raw []byte) (PendingRegistration, error) {
	if !validRecord(raw) {
		return PendingRegistration{}, ErrStorage
	}
	row := object(raw)
	b := []byte(row.str("result"))
	if !validRecord(b) {
		return PendingRegistration{}, ErrStorage
	}
	f := object(b, "draft_id", "status", "message")
	project, id := row.str("project"), f.str("draft_id")
	if !projectID.MatchString(project) || !jobID.MatchString(id) || f.str("status") != "pending_local_confirmation" {
		return PendingRegistration{}, ErrStorage
	}
	return PendingRegistration{project, Receipt{id, f.str("status"), f.str("message")}}, nil
}
