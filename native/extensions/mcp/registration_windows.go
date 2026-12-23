package mcp

import (
	"context"
	"encoding/json"
)

type Registration struct {
	DraftID string `json:"draft_id"`
	CaseID  string `json:"case_id,omitempty"`
	Status  string `json:"status"`
}

// A single statement observes the request and case binding at the same snapshot.
// Multiple retries may refer to the same draft.
const registration = `SELECT json_object('confirmed',EXISTS (
 SELECT 1 FROM cases WHERE project=?1 AND case_id='case-'||?2))
 WHERE EXISTS (
 SELECT 1 FROM requests WHERE project=?1 AND json_extract(result,'$.draft_id')=?2)`

func (s Store) GetRegistration(ctx context.Context, p Principal, project, id string) (Registration, error) {
	raw, e := s.read(ctx, p, project, id, registration)
	if e != nil {
		return Registration{}, e
	}
	return decodeRegistration(raw, id)
}
func decodeRegistration(raw []byte, id string) (Registration, error) {
	var flag struct{ Confirmed *int }
	if json.Unmarshal(raw, &flag) != nil || flag.Confirmed == nil {
		return Registration{}, ErrStorage
	}
	switch *flag.Confirmed {
	case 0:
		return Registration{DraftID: id, Status: "pending_local_confirmation"}, nil
	case 1:
		return Registration{DraftID: id, Status: "confirmed", CaseID: "case-" + id}, nil
	default:
		return Registration{}, ErrStorage
	}
}
