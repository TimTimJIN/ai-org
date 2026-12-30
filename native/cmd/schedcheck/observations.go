package main

import (
	"ai-org/native/extensions/progress"
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// No raw paths, conversation identifiers or item names survive parsing.
type observation struct {
	Claude   bool        `json:",omitempty"`
	Mark     *prefixMark `json:",omitempty"`
	Modified *time.Time  `json:",omitempty"`
	Packed   bool        `json:",omitempty"`
	Version  string
	Run      schedcheck.Session
	BadAt    time.Time
	Skipped  int
}
type dayKey struct{ day, task string }

func observe(raw []byte, info fs.FileInfo, claude bool, first string, o options) (v observation, err error) {
	s := &v.Run
	ok := false
	read := progress.ReadCodex
	if claude {
		read = progress.ReadClaude
	}
	v.Skipped, err = readSession(bytes.NewReader(raw), read, s, func(h io.Reader) (e error) {
		if claude {
			s.Actual, ok, e = schedcheck.ClaudeRun(h, first)
		} else {
			var by string
			s.Actual, by, v.BadAt, e = schedcheck.CodexRun(h)
			if by != "?" {
				v.BadAt = time.Time{}
			}
			if by == o.codexTask {
				s.Task = schedcheck.CodexTask
			} else {
				s.Task = ""
			}
		}
		return
	})
	if err != nil {
		return observation{BadAt: newestStamp(raw, info.ModTime())}, nil
	}
	if claude && !ok {
		return observation{}, nil
	}
	s.Session = ""
	if s.Item != "" {
		s.Item = fingerprint(s.Item)
	}
	return v, nil
}

func (j *journal) gather(o options, names []string, from time.Time, c schedcheck.Config) (map[string]observation, []schedcheck.Session, map[dayKey]int, int, error) {
	cache := maps.Clone(j.Cache)
	if cache == nil {
		cache = map[string]observation{}
	}
	seen := map[string]bool{}
	present := map[bool]bool{}
	lost := map[dayKey]int{}
	var runs, codex []schedcheck.Session
	n := 0
	walk := func(root string, claude bool) error {
		info, e := os.Stat(root)
		if e != nil {
			return e
		}
		if !info.IsDir() {
			return errors.New("conversation directory required")
		}
		return filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() || !strings.HasSuffix(path, ".jsonl") && !packed(path) {
				return nil
			}
			info, e := os.Stat(path)
			if e != nil {
				return e
			}
			if !info.Mode().IsRegular() {
				return errors.New("expected regular conversation file")
			}
			present[claude] = true
			key := fingerprint([]any{claude, strings.TrimSuffix(d.Name(), ".zst")})
			v := cache[key]
			if seen[key] {
				// An unpacked copy takes precedence while archiving.
				if packed(path) {
					return nil
				}
				if !v.Packed {
					n++
					raw, e := os.ReadFile(path)
					if e != nil {
						return e
					}
					if v.Mark == nil || sha256.Sum256(raw) != v.Mark.Hash {
						return errors.New("conflicting conversation copies")
					}
					return nil
				}
			}
			seen[key] = true
			version := fingerprint([]any{info.Size(), info.ModTime().UnixNano()})
			if packed(path) {
				if !v.Packed {
					v.BadAt = info.ModTime()
					if !v.Run.At.IsZero() {
						v.BadAt = v.Run.At
					}
				}
				v.Packed = true
				v.Version = ""
			} else if v.Version != version {
				n++
				v, e = readObservation(path, info, claude, names[0], o, v, version)
				if e != nil {
					return e
				}
			}
			if claude && (!slices.Contains(names, v.Run.Task) || v.Run.Task == schedcheck.CodexTask) {
				v.Run = schedcheck.Session{}
			}
			v.Claude = claude
			cache[key] = v
			return nil
		})
	}
	if o.claude != "" {
		if e := walk(o.claude, true); e != nil {
			return nil, nil, nil, n, e
		}
	}
	if o.codex != "" {
		for _, folder := range []string{"sessions", "archived_sessions"} {
			root := filepath.Join(o.codex, folder)
			if _, e := os.Stat(root); folder == "archived_sessions" && os.IsNotExist(e) {
				continue
			}
			if e := walk(root, false); e != nil {
				return nil, nil, nil, n, e
			}
		}
	}
	if o.claude != "" && !present[true] || o.codex != "" && !present[false] {
		return nil, nil, nil, n, errors.New("empty conversation source")
	}
	// Iterate retained and current observations in the same stable order.
	for _, key := range slices.Sorted(maps.Keys(cache)) {
		v := cache[key]
		claude := v.Claude
		if !v.BadAt.IsZero() {
			for _, name := range names {
				if claude != (name == schedcheck.CodexTask) {
					lost[dayKey{date(v.BadAt), name}]++
				}
			}
		}
		s := v.Run
		if s.At.IsZero() {
			continue
		}
		s.Running = !v.Packed && v.Modified != nil && o.now.Sub(*v.Modified) < quietTime
		if s.Task != "" {
			lost[dayKey{date(s.At), s.Task}] += v.Skipped
		}
		if !claude {
			codex = append(codex, s)
		} else if !s.At.Before(from) && s.Task != schedcheck.CodexTask && slices.Contains(names, s.Task) {
			runs = append(runs, s)
		}
	}
	if o.codex != "" {
		raw, e := readHistory(filepath.Join(filepath.Dir(c.Folder()), "phase2-codex-runs.jsonl"), &j.Ledger)
		if e != nil {
			return nil, nil, nil, n, e
		}
		work, e := schedcheck.Ledger(bytes.NewReader(raw))
		if e != nil {
			return nil, nil, nil, n, e
		}
		for i := range work {
			if strings.TrimSpace(work[i].Item) != "" {
				work[i].Item = fingerprint(work[i].Item)
			}
		}
		schedcheck.Settle(codex, work)
		for _, s := range codex {
			if s.Task == schedcheck.CodexTask && !s.At.Before(from) {
				runs = append(runs, s)
			}
		}
	}
	return cache, runs, lost, n, nil
}

// Read only the original extent, even when a writer keeps appending.
func readObservation(path string, info fs.FileInfo, claude bool, first string, o options, old observation, version string) (observation, error) {
	f, e := os.Open(path)
	if e != nil {
		return observation{}, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, info.Size()))
	if e != nil {
		return observation{}, e
	}
	mark, e := checkPrefix(raw, old.Mark)
	if e != nil {
		return observation{}, &os.PathError{Op: "check", Path: path, Err: e}
	}
	// A writer may be between two writes of the same JSON line.
	end := bytes.LastIndexByte(raw, '\n') + 1
	tail := bytes.TrimSpace(raw[end:])
	partial := len(tail) > 0 && !json.Valid(tail)
	complete := raw
	if partial {
		complete = raw[:end]
	}
	v, e := observe(complete, info, claude, first, o)
	if e != nil {
		return observation{}, e
	}
	after, e := os.Stat(path)
	if e != nil {
		return observation{}, e
	}
	if int64(mark.Size) != info.Size() || after.Size() < info.Size() || !os.SameFile(info, after) {
		return observation{}, errors.New("conversation replaced while reading")
	}
	changed := after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime())
	if !old.Run.At.IsZero() && v.Run.At.IsZero() {
		v.Run = old.Run
		v.BadAt = old.Run.At
	}
	if changed || partial {
		version = ""
		if !v.Run.At.IsZero() {
			v.BadAt = v.Run.At
		} else {
			v.BadAt = info.ModTime()
			if m := stamp.FindSubmatch(raw); m != nil {
				var text string
				if json.Unmarshal(m[1], &text) == nil {
					if start, e := time.Parse(time.RFC3339, text); e == nil {
						v.BadAt = start
					}
				}
			}
		}
	}
	modified := after.ModTime()
	v.Modified = &modified
	v.Version = version
	v.Mark = mark
	return v, nil
}
