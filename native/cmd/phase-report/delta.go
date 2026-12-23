package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

// A delta is for compact local context only. Always re-read the case controls
// and current board before acting. The baseline must be retained by the reader.
type changes struct {
	Scope                  string
	BaseSHA256             string
	BaseRevision, Revision int
	FullBytes              int
	Monitor, State         string
	Next                   any
	Release                release
	Deferred               map[string]string
	Order                  []string
	Steps                  []step
	Evidence               map[string]audit
	Removed                []string
	Runs, Failed, Open     int
	Utilization            *float64
}

// Do not copy local case and owner identifiers into the compact context.
// This is an equality check only, not proof of authority.
func reportScope(parent, owner, from string) string {
	key, _ := json.Marshal([3]string{parent, owner, from})
	return fmt.Sprintf("%x", sha256.Sum256(key))
}

// The reader retains the exact JSON baseline without an outer newline.
// A different encoding or unknown fields must not yield a delta whose digest
// names a reconstructed baseline that the reader never received.
func compactFrom(raw []byte, previous, current report) (any, error) {
	result, err := compact(previous, current)
	if err != nil {
		return nil, err
	}
	if d, ok := result.(changes); ok && d.BaseSHA256 != fmt.Sprintf("%x", sha256.Sum256(bytes.TrimSpace(raw))) {
		return current, nil
	}
	return result, nil
}

func compact(previous, current report) (any, error) {
	if previous.Revision < 1 || previous.Revision >= current.Revision || previous.Handoff.Revision != previous.Revision || previous.Handoff.Head != previous.Release.Head || len(previous.Evidence) == 0 || previous.AsOf.IsZero() || !previous.AsOf.Before(current.AsOf) {
		return nil, fmt.Errorf("invalid baseline")
	}
	// Legacy reports lack scope. A full snapshot resets the local baseline.
	if previous.Scope == "" {
		return current, nil
	}
	if previous.Scope != current.Scope {
		return nil, fmt.Errorf("different case, owner or measurement window")
	}
	base, e := json.Marshal(previous)
	if e != nil {
		return nil, e
	}
	full, e := json.Marshal(current)
	if e != nil {
		return nil, e
	}
	d := changes{Scope: current.Scope,
		BaseSHA256: fmt.Sprintf("%x", sha256.Sum256(base)), BaseRevision: previous.Revision, Revision: current.Revision, FullBytes: len(full),
		Monitor: current.Monitor, State: current.Handoff.State, Next: current.Next, Release: current.Release, Deferred: current.Handoff.Deferred,
		Evidence: map[string]audit{}, Runs: current.Runs.Runs, Failed: current.Runs.Failed, Open: current.Runs.Open, Utilization: current.Runs.Utilization,
	}
	old := map[string]step{}
	for _, s := range previous.Handoff.Steps {
		old[s.ID] = s
	}
	for _, s := range current.Handoff.Steps {
		d.Order = append(d.Order, s.ID)
		if !reflect.DeepEqual(old[s.ID], s) {
			d.Steps = append(d.Steps, s)
		}
	}
	for id, a := range current.Evidence {
		if prior, ok := previous.Evidence[id]; !ok || !reflect.DeepEqual(a, prior) {
			d.Evidence[id] = a
		}
	}
	for id := range previous.Evidence {
		if _, ok := current.Evidence[id]; !ok {
			d.Removed = append(d.Removed, id)
		}
	}
	slices.Sort(d.Removed)
	encoded, e := json.Marshal(d)
	if e != nil {
		return nil, e
	}
	if len(encoded) >= len(full) {
		return current, nil
	}
	return d, nil
}
