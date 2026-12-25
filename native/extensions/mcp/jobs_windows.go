// Package mcp contains offline migration probes, not an HTTP listener.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
)

var (
	ErrUnavailable = errors.New("record unavailable")
	ErrStorage     = errors.New("state unavailable")
	projectID      = regexp.MustCompile("^[a-zA-Z0-9_-]{1,80}$")
	jobID          = regexp.MustCompile("^[0-9a-f]{32}$")
)

// Principal is supplied by a trusted verifier, never decoded from client input.
type Principal struct {
	Subject, ClientID string
	Scopes            []string
}

type Job struct {
	ID      string  `json:"id"`
	Case    string  `json:"case_id"`
	Profile string  `json:"profile"`
	Status  string  `json:"status"`
	Detail  *string `json:"detail"`
	Created float64 `json:"created"`
	Updated float64 `json:"updated"`
}

type Store struct {
	Path     string
	Projects map[string]bool
	Held     bool // This process has the lock of the server already.
}

func (s Store) readAllowed(principal Principal, project, id string) bool {
	return s.projectAllowed(principal, project) && jobID.MatchString(id)
}
func (s Store) projectAllowed(principal Principal, project string) bool {
	return s.actionAllowed(principal, project, "get_job")
}
func (s Store) actionAllowed(principal Principal, project, action string) bool {
	required := "cases:read"
	if action == "pause_case" || action == "resume_case" {
		required = "cases:control"
	}
	if action == "request_pc_task" {
		return s.actionAllowed(principal, project, "request_research") && slices.Contains(principal.Scopes, "pc:run")
	}
	if action == "propose_pc_task" {
		for _, scope := range baseScopes {
			if !slices.Contains(principal.Scopes, scope) {
				return false
			}
		}
	}
	if action == "request_research" {
		required = "research:run"
	}
	if action == "register_case" || action == "confirm_case" {
		required = "cases:write"
	}
	if action == "list_artifacts" || action == "get_artifact" {
		required = "artifacts:read"
	}
	return slices.Contains(principal.Scopes, required) && projectID.MatchString(principal.ClientID) && principal.Subject == project && projectID.MatchString(project) && s.Projects[project]
}

func (s Store) read(ctx context.Context, principal Principal, project, id, sql string) ([]byte, error) {
	if !s.readAllowed(principal, project, id) {
		return nil, ErrUnavailable
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	raw, err := readOne(s.Path, project, id, sql)
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	return raw, err
}

func (s Store) GetJob(ctx context.Context, principal Principal, project, id string) (Job, error) {
	raw, err := s.read(ctx, principal, project, id, query)
	if err != nil {
		return Job{}, err
	}
	return decodeJob(raw, id)
}
func decodeJob(raw []byte, id string) (Job, error) {
	var j Job
	if json.Unmarshal(raw, &j) != nil || j.ID != id || j.Status == "" {
		return Job{}, ErrStorage
	}
	return j, nil
}

const query = `SELECT json_object('id',id,'case_id',case_id,'profile',profile,'status',status,
'detail',detail,'created',json(printf('%!.17g',created)),'updated',json(printf('%!.17g',updated))) FROM jobs WHERE project=? AND id=?`
