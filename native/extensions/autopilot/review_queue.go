package autopilot

import (
	"encoding/json"
	"sort"
)

// Review requests are advisory only. One snapshot per item and evidence
// revision. Only explicitly unsent requests are eligible for selection.
type reviewCandidate struct {
	ID, Author, Claude, Gemini string
	Revision                   int
	Priority, Age              *int
	Blocked                    *bool
}

type ReviewTarget struct {
	ID       string
	Revision int
}

func validReviewState(s string) bool {
	switch s {
	case "unsent", "sent", "reviewed", "clarify", "blocked":
		return true
	}
	return false
}

func (r reviewCandidate) valid() bool {
	return validReviewID(r.ID) && r.Revision > 0 && r.Priority != nil && *r.Priority >= 0 && *r.Priority <= 3 &&
		r.Age != nil && *r.Age >= 0 && r.Blocked != nil && validReviewState(r.Claude) && validReviewState(r.Gemini) &&
		(r.Author == "Claude" || r.Author == "Codex" || r.Author == "Gemini")
}

// ReviewQueue rejects ambiguous snapshots, including duplicate items across
// revisions. A separate session must handle a model's own implementation.
func ReviewQueue(raw []byte, reviewer string) ([]ReviewTarget, error) {
	var entries []json.RawMessage
	if reviewer != "Claude" && reviewer != "Gemini" || decode(raw, &entries) != nil || entries == nil {
		return nil, invalid
	}
	seen := map[string]bool{}
	var pool []reviewCandidate
	for _, entry := range entries {
		var r reviewCandidate
		if decodeCheckpoint(entry, &r) != nil || !r.valid() || seen[r.ID] {
			return nil, invalid
		}
		seen[r.ID] = true
		state := r.Claude
		if reviewer == "Gemini" {
			state = r.Gemini
		}
		if state == "unsent" && !*r.Blocked && r.Author != reviewer {
			pool = append(pool, r)
		}
	}
	sort.Slice(pool, func(i, j int) bool {
		a, b := pool[i], pool[j]
		if *a.Priority != *b.Priority {
			return *a.Priority < *b.Priority
		}
		if *a.Age != *b.Age {
			return *a.Age > *b.Age
		}
		return a.ID < b.ID
	})
	out := make([]ReviewTarget, 0, len(pool))
	for _, r := range pool {
		out = append(out, ReviewTarget{r.ID, r.Revision})
	}
	return out, nil
}
func validReviewID(id string) bool {
	if len(id) < 4 || len(id) > 7 || (id[:3] != "P1-" && id[:3] != "P2-") {
		return false
	}
	if id[3] < '1' || id[3] > '9' {
		return false
	}
	for i := 4; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return true
}
