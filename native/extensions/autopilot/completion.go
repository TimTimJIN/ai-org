package autopilot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"unicode/utf8"
)

// Completion describes a specific relay exit observed by the lock holder.
// The queue run ID differs from the relay's own ID.
type Completion struct {
	Case, Run, Relay, Step, Digest string
	Index                          int
	Exit                           *int
}

type Position struct {
	Digest  string `json:"digest"`
	Next    int    `json:"next"`
	Pending string `json:"pending"`
}

// CompletedCursor only proposes a position. The caller still owns the lock,
// checks case controls and cleanup, and persists the position atomically.
func CompletedCursor(root *os.Root, c Completion) (Position, error) {
	if c.Exit == nil || *c.Exit != 0 || !caseID.MatchString(c.Case) || !stepID.MatchString(c.Run) || !stepID.MatchString(c.Relay) || c.Index < 0 {
		return Position{}, ErrBlocked
	}
	blocked := func() bool {
		return present(root, "STOP") || held(root, c.Case) || present(root, "continuous-"+c.Case+".lock") || !LockedBy(root, c.Case, c.Run)
	}
	if blocked() {
		return Position{}, ErrBlocked
	}
	base := "queue-" + c.Case
	data, err := read(root, base+".json", "")
	sum := sha256.Sum256(data)
	var q queue
	if err != nil || hex.EncodeToString(sum[:]) != c.Digest || decode(data, &q) != nil || !q.validFor(c.Case) || c.Index >= len(q.Steps) || q.Steps[c.Index].ID != c.Step {
		return Position{}, ErrBlocked
	}
	result, err := read(root, "results/"+c.Run+".json", "")
	var done struct {
		Run           string `json:"run_id"`
		Kind, Outcome string
	}
	if err != nil || !uniqueObject(result) || json.Unmarshal(result, &done) != nil || done.Run != c.Relay || done.Kind != "done" || done.Outcome != "done" {
		return Position{}, ErrBlocked
	}
	data, err = read(root, base+".state.json", "")
	var current cursor
	if err != nil || !uniqueObject(data) || decode(data, &current) != nil || current.Next == nil || *current.Next != c.Index || current.Digest != c.Digest || current.Pending == nil || *current.Pending != c.Run || blocked() {
		return Position{}, ErrBlocked
	}
	return Position{Digest: c.Digest, Next: c.Index + 1}, nil
}

// Reject ambiguous top-level fields before decoding the flat completion
// records. Go otherwise accepts the last occurrence, including case aliases.
func uniqueObject(raw []byte) bool {
	return checkedObject(raw, false)
}

// Configurations shared with a case-sensitive reader must use canonical
// lowercase keys. The nested values are checked separately by the caller.
func configObject(raw []byte) bool { return checkedObject(raw, true) }

func checkedObject(raw []byte, lowercase bool) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') || !utf8.Valid(raw) {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return false
		}
		for _, ch := range key {
			if ch > 127 || lowercase && ch >= 'A' && ch <= 'Z' {
				return false
			}
		}
		key = strings.ToLower(key)
		if seen[key] || d.Decode(new(json.RawMessage)) != nil {
			return false
		}
		seen[key] = true
	}
	tok, err := d.Token()
	return err == nil && tok == json.Delim('}')
}
