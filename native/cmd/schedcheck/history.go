package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func dailyLog(raw []byte, previous issues, now time.Time) (log []schedcheck.Logged, bad map[string]int, unknown int, current issues) {
	current = issues{}
	bad = map[string]int{}
	lineNo := 0
	for line := range bytes.Lines(raw) {
		lineNo++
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
				current.record(previous, lineNo, line, stamp.Start[:10], now)
				bad[stamp.Start[:10]]++
				continue
			}
		}
		current.record(previous, lineNo, line, "", now)
		unknown++
	}
	return
}

// Date undated errors once, even if the same input is scanned every day.
type issues map[string]string

func (m issues) record(previous issues, lineNo int, line []byte, day string, now time.Time) {
	key := fmt.Sprintf("%d-%s", lineNo, fingerprint(line))
	if day == "" {
		day = previous[key]
	}
	if day == "" {
		day = date(now)
	}
	m[key] = day
}

func (j journal) warnings(w io.Writer, now time.Time) {
	cutoff := date(now.AddDate(0, 0, -7))
	recent := func(day string) bool { return day >= cutoff && day <= date(now) }
	for _, h := range []struct {
		name string
		mark *prefixMark
		bad  issues
	}{{"ログ", j.Log, j.LogIssues}, {"台帳", j.Ledger, j.LedgerIssues}} {
		if h.mark != nil && recent(h.mark.Frozen) {
			fmt.Fprintf(w, "注意 %s差替による固定 %sまで（%s）\n", h.name, h.mark.Frozen, h.mark.Replaced)
		}
		n := 0
		for _, day := range h.bad {
			if recent(day) {
				n++
			}
		}
		if n > 0 {
			fmt.Fprintf(w, "注意 %s不正行 %d\n", h.name, n)
		}
	}
	if j.Unmatched > 0 || j.UnreadableRows > 0 {
		fmt.Fprintf(w, "注意 %s 集計期間全体の台帳行 会話不一致 %d・会話読取不能 %d（回数・待機率に欠落の可能性）\n", j.ScanDay, j.Unmatched, j.UnreadableRows)
	}
	if recent(j.ScanDay) && (j.ClaudeGaps+j.CodexGaps) > 0 {
		fmt.Fprintf(w, "注意 %s 読めなかった範囲 Claude %d・Codex %d\n", j.ScanDay, j.ClaudeGaps, j.CodexGaps)
	}
	for i, d := range j.Days {
		if !recent(d.Date) {
			continue
		}
		for k, r := range d.Rows {
			if r.Runs != 0 {
				continue
			}
			runs := 0
			if d.Date == j.Start {
				if k < len(j.FirstPrevious) {
					runs = j.FirstPrevious[k]
				}
			} else if i > 0 && k < len(j.Days[i-1].Rows) {
				prev := j.Days[i-1].Rows[k]
				if prev.Agent == r.Agent && prev.Task == r.Task {
					runs = prev.Runs
				}
			}
			if runs > 0 {
				fmt.Fprintf(w, "注意 %s %s #%d 前日%d回、当日確認分0回\n", d.Date, r.Agent, r.Task, runs)
			}
		}
	}
}
