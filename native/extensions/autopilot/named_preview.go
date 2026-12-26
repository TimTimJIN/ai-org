package autopilot

// Rationale: json.Valid enforces strict grammar and a single value with no
// trailing data. The token walk then compares decoded names exactly, so
// duplicates, case aliases and unknown fields fail. Nulls and wrong types are
// rejected by the typed helpers. Shape is checked after the walk, so field
// order is irrelevant. Pure validation only: true grants no authorization.

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// ValidQueuePreview reports whether raw is a well-formed preview response for
// the named queue case id.
func ValidQueuePreview(raw []byte, id string) bool {
	if len(raw) > MaxPreviewBytes || !validCaseID(id) || !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !nextDelim(dec, '{') {
		return false
	}
	seen := make(map[string]bool, 4)
	var action string
	for dec.More() {
		name, ok := nextString(dec)
		if !ok || seen[name] {
			return false
		}
		seen[name] = true
		if name == "minutes" {
			if !nextMinutes(dec) {
				return false
			}
			continue
		}
		switch name {
		case "action", "case", "mode", "why":
		default:
			return false
		}
		value, ok := nextString(dec)
		if !ok {
			return false
		}
		switch name {
		case "action":
			action = value
		case "case":
			ok = value == id
		case "mode":
			ok = value == "unattended"
		case "why":
			ok = validQueuePreviewWhy(value)
		}
		if !ok {
			return false
		}
	}
	if !nextDelim(dec, '}') || !seen["action"] || !seen["case"] {
		return false
	}
	switch action {
	case "would_run":
		return len(seen) == 4 && seen["mode"] && seen["minutes"]
	case "none":
		return len(seen) == 3 && seen["why"]
	}
	return false
}

func validQueuePreviewWhy(why string) bool {
	switch why {
	case "stopped", "held", "locked", "schedule_conflict", "interrupted", "no_queue",
		"uninitialized", "changed", "complete", "outside", "limit", "usage", "blocked":
		return true
	}
	return false
}
