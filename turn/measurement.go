package turn

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strconv"
	"time"
)

// This opt-in record has no summary, session name or project path.
type workPart struct {
	Run                string
	Part               int
	Actor, Lead, Stage string
	Reviewer, Previous string
	Start, End         time.Time
	Completed, Rework  bool
	Tokens             *int64
}

var metricID = regexp.MustCompile("^[a-f0-9]{32}$")

func knownActor(s string) bool {
	switch s {
	case "Claude Code", "Codex", "Antigravity", "Gemini":
		return true
	}
	return false
}
func (v workPart) valid() bool {
	if !metricID.MatchString(v.Run) || !knownActor(v.Actor) || !knownActor(v.Lead) || v.Start.Year() < 2000 || v.Start.Year() > 2100 {
		return false
	}
	if v.Reviewer != "" && (!knownActor(v.Reviewer) || v.Actor == v.Reviewer) {
		return false
	}
	if v.Previous != "" && (v.Part != 0 || !knownActor(v.Previous) || v.Previous == v.Lead) {
		return false
	}
	if v.Tokens != nil && (*v.Tokens < 0 || *v.Tokens > 1_000_000_000_000) {
		return false
	}
	switch v.Stage {
	case "work", "verify", "review_wait", "user_wait", "maintenance", "manual_stop", "unclassified":
		return true
	}
	return false
}
func closeParts(r row, now time.Time) ([]workPart, error) {
	raw, ok := r["measurement_v1"]
	if !ok {
		return nil, nil
	}
	data, err := json.Marshal(raw)
	var parts []workPart
	if err != nil || json.Unmarshal(data, &parts) != nil || len(parts) == 0 || len(parts) > 256 {
		return nil, invalid
	}
	for i, p := range parts {
		if p.Part != i || !p.valid() || p.Run != parts[0].Run || p.Actor != parts[0].Actor || p.Lead != parts[0].Lead || p.Completed {
			return nil, invalid
		}
		if i == len(parts)-1 {
			if !p.End.IsZero() {
				return nil, invalid
			}
			p.End = now
			parts[i] = p
		} else if !p.End.Equal(parts[i+1].Start) {
			return nil, invalid
		}
		if p.End.Year() > 2100 || p.End.Sub(p.Start) < time.Millisecond || p.End.Sub(p.Start) > 7*24*time.Hour {
			return nil, invalid
		}
	}
	return parts, nil
}
func (b *board) markPart(r row, a []string) (string, error) {
	if len(a) == 1 && a[0] == "discard" {
		delete(r, "measurement_v1")
		return "計測を取り消しました", b.commit(change{b.path("turn.json"), b.turns})
	}
	if len(a) == 2 && a[0] == "tokens" {
		parts, err := closeParts(r, b.now)
		n, e := strconv.ParseInt(a[1], 10, 64)
		if err != nil || e != nil || n < 0 || n > 1_000_000_000_000 || len(parts) == 0 {
			return "", invalid
		}
		last := &parts[len(parts)-1]
		if last.Tokens != nil && *last.Tokens != n {
			return "", invalid
		}
		last.Tokens = &n
		last.End = time.Time{}
		r["measurement_v1"] = parts
		return "計測量を記録しました", b.commit(change{b.path("turn.json"), b.turns})
	}
	if len(a) != 5 && len(a) != 6 {
		return "", invalid
	}
	parts, err := closeParts(r, b.now)
	if err != nil || len(parts) >= 256 {
		return "", invalid
	}
	p := workPart{Lead: a[0], Actor: a[1], Stage: a[2], Part: len(parts), Start: b.now}
	if a[3] != "-" {
		p.Reviewer = a[3]
	}
	if a[4] != "-" {
		p.Previous = a[4]
	}
	if len(a) == 6 {
		if a[5] != "rework" {
			return "", invalid
		}
		p.Rework = true
	}
	if len(parts) == 0 {
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return "", invalid
		}
		p.Run = hex.EncodeToString(id[:])
	} else {
		p.Run = parts[0].Run
		if p.Actor != parts[0].Actor || p.Lead != parts[0].Lead {
			return "", invalid
		}
	}
	if !p.valid() {
		return "", invalid
	}
	r["measurement_v1"] = append(parts, p)
	return "計測 " + p.Run, b.commit(change{b.path("turn.json"), b.turns})
}
func (b *board) finishParts(r row, done bool, changes []change) ([]change, error) {
	parts, err := closeParts(r, b.now)
	if err != nil || len(parts) == 0 {
		return changes, err
	}
	parts[len(parts)-1].Completed = done
	path := b.path("timeline-" + parts[0].Run + ".json")
	info, err := b.lstat(path)
	if err == nil {
		// Interrupted before turn removal. Only reuse the exact canonical record.
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return nil, invalid
		}
		raw, e := b.read(path)
		var prior []workPart
		if e != nil || json.Unmarshal(raw, &prior) != nil || len(prior) != len(parts) {
			return nil, invalid
		}
		i := len(parts) - 1
		end := prior[i].End
		if end.After(b.now) || end.Sub(parts[i].Start) < time.Millisecond {
			return nil, invalid
		}
		parts[i].End = end
		want, e := encode(parts, true)
		if e != nil || !bytes.Equal(want, raw) {
			return nil, invalid
		}
		return changes, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, invalid
	}
	return append(changes, change{path, parts}), nil
}
