package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"
)

type prefixMark struct {
	Size     int
	Hash     [32]byte
	Replaced string `json:",omitempty"`
	Frozen   string `json:",omitempty"`
}

func (old *prefixMark) matches(raw []byte) bool {
	return old == nil || old.Size >= 0 && len(raw) >= old.Size && sha256.Sum256(raw[:old.Size]) == old.Hash
}

func (j *journal) readHistory(path string, old **prefixMark, now time.Time) ([]byte, error) {
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("empty history")
	}
	mark := &prefixMark{Size: len(raw), Hash: sha256.Sum256(raw)}
	if prev := *old; prev != nil {
		mark.Frozen, mark.Replaced = prev.Frozen, prev.Replaced
		if !prev.matches(raw) {
			mark.Replaced = now.Format(time.RFC3339)
			if len(j.Days) > 0 {
				mark.Frozen = j.Days[len(j.Days)-1].Date
			}
		}
	}
	*old = mark
	return raw, nil
}

var brokenStart = regexp.MustCompile(`(?i)"start"\s*:\s*"(\d{4}-\d\d-\d\d)\b`)

func dailyLog(raw []byte) (log []schedcheck.Logged, bad map[string]int, unknown int) {
	bad = map[string]int{}
	for line := range bytes.Lines(raw) {
		entries, n, _ := parseLog(line)
		if n == 0 && len(entries) == 1 && strings.TrimSpace(entries[0].Item) != "" && strings.TrimSpace(entries[0].Summary) != "" {
			l := entries[0]
			l.Item = fingerprint(l.Item)
			log = append(log, l)
			continue
		}
		var stamp struct{ Start string }
		if json.Unmarshal(line, &stamp) != nil {
			if m := brokenStart.FindSubmatch(line); m != nil {
				stamp.Start = string(m[1])
			}
		}
		if len(stamp.Start) >= 10 {
			if _, e := time.Parse(time.DateOnly, stamp.Start[:10]); e == nil {
				bad[stamp.Start[:10]]++
				continue
			}
		}
		unknown++
	}
	return
}
