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
	Size int
	Hash [32]byte
}

func checkPrefix(raw []byte, old *prefixMark) (*prefixMark, error) {
	if old != nil && (len(raw) < old.Size || sha256.Sum256(raw[:old.Size]) != old.Hash) {
		return nil, errors.New("history shortened or replaced")
	}
	return &prefixMark{len(raw), sha256.Sum256(raw)}, nil
}

func readHistory(path string, old **prefixMark) ([]byte, error) {
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	mark, e := checkPrefix(raw, *old)
	if e != nil {
		return nil, &os.PathError{Op: "check", Path: path, Err: e}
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
