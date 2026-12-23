package knowledge

import (
	"encoding/json"
	"time"
)

// Seed accepts an ordered local JSON array. Validate links before the first
// write. Each publication is independent; reruns skip IDs already recorded.
func Seed(root string, raw []byte) (int, error) {
	var inputs []json.RawMessage
	if json.Unmarshal(raw, &inputs) != nil || len(inputs) == 0 {
		return 0, ErrRecord
	}
	existing, e := Records(root)
	if e != nil {
		return 0, e
	}
	known := map[string]bool{}
	for _, r := range existing {
		known[r.ID()] = true
	}
	var pending []json.RawMessage
	for _, b := range inputs {
		r, e := Parse(b)
		if e != nil {
			return 0, e
		}
		if known[r.ID()] {
			continue
		}
		if e = r.checkLinks(existing); e != nil {
			return 0, e
		}
		prepared, _, e := r.stamp(time.Now())
		if e != nil {
			return 0, e
		}
		existing = append(existing, prepared)
		pending = append(pending, b)
	}
	for _, b := range pending {
		if _, e = Add(root, b); e != nil {
			return 0, e
		}
	}
	return len(existing), nil
}
