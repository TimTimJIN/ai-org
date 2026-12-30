package main

import (
	"ai-org/native/extensions/progress"
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"cmp"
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
	// Survives packing, which clears Version. Older entries lack the turn check.
	TurnsChecked bool        `json:",omitempty"`
	Damaged      *prefixMark `json:",omitempty"` // Last trusted prefix, independent of the current copy.
	Claude       bool        `json:",omitempty"`
	Mark         *prefixMark `json:",omitempty"`
	Modified     *time.Time  `json:",omitempty"`
	Packed       bool        `json:",omitempty"`
	Version      string
	Run          schedcheck.Session
	BadAt        time.Time
	Skipped      int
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
	if claude {
		s.Session = ""
	} else {
		v.TurnsChecked = true
		s.Session = fingerprint(s.Session)
	}
	if s.Item != "" {
		s.Item = fingerprint(s.Item)
	}
	return v, nil
}

var walkConversations = filepath.WalkDir

func (j *journal) gather(o options, names []string, from time.Time, c schedcheck.Config) (map[string]observation, []schedcheck.Session, map[dayKey]int, int, error) {
	cache := maps.Clone(j.Cache)
	if cache == nil {
		cache = map[string]observation{}
	}
	groups := map[string][]copyFile{}
	j.ClaudeGaps, j.CodexGaps = 0, 0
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
		return walkConversations(root, func(path string, d fs.DirEntry, e error) error {
			if path == root {
				return e
			}
			if e != nil {
				if !os.IsNotExist(e) {
					if claude {
						j.ClaudeGaps++
					} else {
						j.CodexGaps++
					}
				}
				return nil
			}
			if claude && d != nil && d.IsDir() && strings.EqualFold(d.Name(), "subagents") {
				return filepath.SkipDir
			}
			if !strings.HasSuffix(path, ".jsonl") && !packed(path) {
				return nil
			}
			present[claude] = true
			rel, _ := filepath.Rel(root, path)
			// Project and date directories change on moves. Only top-level sessions migrate.
			name := strings.TrimSuffix(filepath.Base(path), ".zst")
			if claude {
				parts := strings.Split(filepath.ToSlash(rel), "/")
				if len(parts) > 2 {
					name = strings.TrimSuffix(strings.Join(parts[1:], "/"), ".zst")
				}
			}
			key := fingerprint([]any{claude, name})
			info, _ := os.Stat(path)
			groups[key] = append(groups[key], copyFile{path, info, claude})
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
	if o.claude != "" && !present[true] && j.ClaudeGaps == 0 || o.codex != "" && !present[false] && j.CodexGaps == 0 {
		return nil, nil, nil, n, errors.New("empty conversation source")
	}
	unreadableIDs := map[string]bool{}
	for key, files := range groups {
		v, reads := readCopies(files, names[0], o, cache[key])
		n += reads
		v.Claude = files[0].claude
		if v.Claude && (!slices.Contains(names, v.Run.Task) || v.Run.Task == schedcheck.CodexTask) {
			if v.Run.Task != "" {
				v.BadAt = time.Time{}
			}
			v.Run = schedcheck.Session{}
		}
		if !v.Claude && (!v.TurnsChecked || !v.BadAt.IsZero()) {
			if id := fileSession(files[0].path); id != "" {
				unreadableIDs[fingerprint(id)] = true
			}
		}
		cache[key] = v
	}
	// Iterate retained and current observations in the same stable order.
	for _, key := range slices.Sorted(maps.Keys(cache)) {
		v := cache[key]
		claude := v.Claude
		if !claude && (!v.TurnsChecked || !v.BadAt.IsZero()) && v.Run.Session != "" {
			unreadableIDs[v.Run.Session] = true
		}
		if !v.BadAt.IsZero() {
			for _, name := range names {
				if claude != (name == schedcheck.CodexTask) && (v.Run.Task == "" || v.Run.Task == name) {
					lost[dayKey{date(v.BadAt), name}]++
				}
			}
		}
		s := v.Run
		if s.At.IsZero() {
			continue
		}
		if !v.BadAt.IsZero() && (s.Outcome == schedcheck.Wait || s.Outcome == schedcheck.Hold) {
			s.Outcome = ""
			s.Shown = time.Time{}
		}
		s.Running = v.Modified != nil && o.now.Sub(*v.Modified) < quietTime
		if s.Task != "" {
			lost[dayKey{date(s.At), s.Task}] += v.Skipped
		}
		if !claude {
			if !v.TurnsChecked || !v.BadAt.IsZero() {
				// Retain the interval as a competitor, but never assign a legacy start.
				s.Cutoff = s.At
				s.Session = ""
			}
			codex = append(codex, s)
		} else if !s.At.Before(from) && s.Task != schedcheck.CodexTask && slices.Contains(names, s.Task) {
			runs = append(runs, s)
		}
	}
	if o.codex != "" {
		raw, e := j.readHistory(filepath.Join(filepath.Dir(c.Folder()), ledgerName), &j.Ledger, o.now)
		if e != nil {
			return nil, nil, nil, n, e
		}
		var l ledgerData
		j.BadLedger = 0
		previous := j.LedgerIssues
		j.LedgerIssues = issues{}
		lineNo := 0
		for line := range bytes.Lines(raw) {
			lineNo++
			err := l.add(line)
			var stamp struct {
				At time.Time
			}
			decode := json.Unmarshal(line, &stamp)
			if err != nil || decode != nil && len(bytes.TrimSpace(line)) > 0 {
				j.BadLedger++
				day := ""
				if !stamp.At.IsZero() {
					day = date(stamp.At)
				}
				j.LedgerIssues.record(previous, lineNo, line, day, o.now)
				continue
			}
		}
		// gather also reads the preceding day solely for rate comparison.
		l.window = &ledgerWindow{from: from.AddDate(0, 0, 1), now: o.now, unreadable: unreadableIDs}
		j.Unmatched = l.settle(codex, true)
		j.UnreadableRows = l.window.unreadableRows
		for _, s := range codex {
			if s.Task == schedcheck.CodexTask && !s.At.Before(from) {
				runs = append(runs, s)
			}
		}
	}
	return cache, runs, lost, n, nil
}

type copyFile struct {
	path   string
	info   fs.FileInfo
	claude bool
}

func (v observation) unrelated() bool {
	return v.Mark != nil && v.Run.Task == "" && v.BadAt.IsZero()
}

// A shorter or divergent copy cannot rule out a known ledger overlap.
func (v *observation) retainInterval(prev observation) {
	if prev.Run.Task != "" || v.Run.Task != "" || prev.Run.At.IsZero() {
		return
	}
	if v.Run.At.IsZero() || prev.Run.At.Before(v.Run.At) {
		v.Run.At = prev.Run.At
	}
	if prev.Run.End.After(v.Run.End) {
		v.Run.End = prev.Run.End
	}
}

func (v *observation) unreadable(at time.Time) {
	if !v.Run.At.IsZero() {
		v.BadAt = v.Run.At
	} else if v.BadAt.IsZero() {
		v.BadAt = at
	}
}

func readCopies(files []copyFile, first string, o options, old observation) (observation, int) {
	var plain []copyFile
	var packedAt time.Time
	failed := false
	for _, f := range files {
		if f.info == nil || !f.info.Mode().IsRegular() {
			failed = true
			continue
		}
		if packed(f.path) {
			if packedAt.IsZero() {
				packedAt = f.info.ModTime()
			}
			continue
		}
		plain = append(plain, f)
	}
	slices.SortStableFunc(plain, func(a, b copyFile) int { return cmp.Compare(a.info.Size(), b.info.Size()) })
	var chosen observation
	reads := 0
	for _, f := range plain {
		// Re-read older caches that may have stale task, damage or interval data.
		prefix := "3:"
		if !f.claude {
			prefix = "4:"
		}
		version := prefix + fingerprint([]any{f.info.Size(), f.info.ModTime().UnixNano()})
		if len(files) == 1 && old.Version == version && (f.claude || old.Run.At.IsZero() || old.Run.Session != "") {
			return old, 0
		}
		reads++
		v, extends, e := readCopy(f.path, f.info, f.claude, first, o, old, version, chosen.Mark)
		if e != nil {
			failed = true
			continue
		}
		if chosen.Mark != nil && !extends {
			if !chosen.unrelated() || !v.unrelated() {
				failed = true
			}
			if chosen.Run.Task != "" && v.Run.Task == "" {
				continue
			}
		}
		if chosen.Run.Task != "" && v.Run.Task != "" && chosen.Run.End.After(v.Run.End) {
			v.Run.End = chosen.Run.End
		}
		if !f.claude {
			v.retainInterval(chosen)
			// Any current copy may still be receiving writes.
			if chosen.Modified != nil && chosen.Modified.After(*v.Modified) {
				v.Modified = chosen.Modified
			}
		}
		chosen = v
	}
	if chosen.Mark == nil {
		chosen = old
		chosen.Version = ""
		chosen.Packed = !packedAt.IsZero()
		if chosen.Packed && chosen.Mark == nil {
			chosen.unreadable(packedAt)
		}
	}
	if failed {
		if old.Damaged != nil && chosen.Damaged == nil {
			end := chosen.Run.End
			chosen = old
			if end.After(chosen.Run.End) {
				chosen.Run.End = end
			}
		}
		chosen.Version = ""
		if !chosen.unrelated() {
			chosen.unreadable(o.now)
		}
	}
	return chosen, reads
}

// Read only the original extent, even when a writer keeps appending.
func readObservation(path string, info fs.FileInfo, claude bool, first string, o options, old observation, version string) (observation, error) {
	v, _, e := readCopy(path, info, claude, first, o, old, version, nil)
	return v, e
}

func readCopy(path string, info fs.FileInfo, claude bool, first string, o options, old observation, version string, shorter *prefixMark) (observation, bool, error) {
	f, e := os.Open(path)
	if e != nil {
		return observation{}, false, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, info.Size()))
	if e != nil {
		return observation{}, false, e
	}
	mark := &prefixMark{Size: len(raw), Hash: sha256.Sum256(raw)}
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
		return observation{}, false, e
	}
	after, e := os.Stat(path)
	if e != nil {
		return observation{}, false, e
	}
	if int64(mark.Size) != info.Size() || after.Size() < info.Size() || !os.SameFile(info, after) {
		return observation{}, false, errors.New("conversation replaced while reading")
	}
	changed := after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime())
	v.Mark = mark
	trusted := old.Mark
	if old.Damaged != nil {
		trusted = old.Damaged
	}
	if old.Run.Task != "" && (!trusted.matches(raw) || v.Run.Task != old.Run.Task || old.Damaged != nil && (changed || partial)) {
		end := v.Run.End
		v.Run = old.Run
		v.TurnsChecked = old.TurnsChecked
		if end.After(v.Run.End) {
			v.Run.End = end
		}
		v.Skipped = old.Skipped
		v.BadAt = old.Run.At
		v.Damaged = trusted
	}
	modified := after.ModTime()
	v.Modified = &modified
	if !claude {
		if old.unrelated() && len(bytes.TrimSpace(complete)) == 0 {
			v.BadAt = time.Time{}
		}
		v.retainInterval(old)
	}
	if changed || partial {
		version = ""
		unknown := len(bytes.TrimSpace(complete)) == 0 && !old.unrelated()
		if !v.unrelated() || unknown {
			v.BadAt = firstStamp(raw, info.ModTime())
			v.unreadable(info.ModTime())
		}
	}
	v.Version = version
	return v, shorter.matches(raw), nil
}

func firstStamp(raw []byte, fallback time.Time) time.Time {
	m := stamp.FindSubmatch(raw)
	var text string
	if m != nil && json.Unmarshal(m[1], &text) == nil {
		if start, e := time.Parse(time.RFC3339, text); e == nil {
			return start
		}
	}
	return fallback
}
