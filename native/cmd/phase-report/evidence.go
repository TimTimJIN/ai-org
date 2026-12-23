package main

import (
	"ai-org/native/extensions/autopilot"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Records are local attestations. Checking the scope and immutable git
// revision does not authenticate their author or enact a release.
type evidence struct {
	MajorAt, CorrectedAt, RecheckedAt   *time.Time
	Item, Commit, Kind, Result, Summary string
	Recorded                            time.Time
}

// A major finding requires a recorded fix followed by a later independent
// review. The local report cannot verify who authored these attestations.
func (r evidence) resolved() bool {
	if r.MajorAt == nil && r.CorrectedAt == nil && r.RecheckedAt == nil {
		return true
	}
	return (r.Kind == "claude" || r.Kind == "gemini") && r.MajorAt != nil && r.CorrectedAt != nil && r.RecheckedAt != nil && !r.MajorAt.IsZero() && r.MajorAt.Before(*r.CorrectedAt) && r.CorrectedAt.Before(*r.RecheckedAt) && !r.RecheckedAt.After(r.Recorded)
}

type audit struct {
	Stage   string
	Missing []string
}

// A second result or timestamp must not replace the first one during decoding.
func uniqueFields(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') || !utf8.Valid(raw) {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		for _, c := range key {
			if c > 127 {
				return false
			}
		}
		key = strings.ToLower(key)
		if err != nil || !ok || seen[key] || d.Decode(new(json.RawMessage)) != nil {
			return false
		}
		seen[key] = true
	}
	tok, err := d.Token()
	return err == nil && tok == json.Delim('}')
}

func validateRecord(root *os.Root, item, commit, kind string, at time.Time, latest *time.Time) bool {
	if root == nil {
		return false
	}
	path := item + "-" + commit + "-" + kind + ".json"
	st, e := root.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
		return false
	}
	f, e := root.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	var r evidence
	raw, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil || len(raw) > 32768 || !uniqueFields(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF || r.Item != item || r.Commit != commit || r.Kind != kind || r.Result != "pass" || r.Recorded.IsZero() || r.Recorded.After(at) || strings.TrimSpace(r.Summary) == "" || !r.resolved() {
		return false
	}
	if (kind == "release" || kind == "acceptance") && r.Recorded.Before(*latest) {
		return false
	}
	if latest.Before(r.Recorded) {
		*latest = r.Recorded
	}
	return true
}

func checkEvidence(root *os.Root, w autopilot.Work, commit string, at time.Time) audit {
	a := audit{}
	if !regexp.MustCompile("^[0-9a-f]{40}$").MatchString(commit) || w.Commit == "" || !strings.HasPrefix(commit, w.Commit) {
		return audit{"unverified_commit", []string{"commit"}}
	}
	var latest time.Time
	for _, check := range []struct {
		kind  string
		claim *bool
	}{
		{"criteria", &w.Criteria}, {"tests", &w.Tests}, {"claude", &w.Claude}, {"gemini", &w.Gemini}, {"release", &w.Released}, {"acceptance", &w.Accepted},
	} {
		if *check.claim && !validateRecord(root, w.ID, commit, check.kind, at, &latest) {
			*check.claim = false
			a.Missing = append(a.Missing, check.kind)
		}
	}
	a.Stage = w.Stage(at)
	return a
}

// A local tracking ref is only a consistency check, never proof of a live
// remote. Rollback must invalidate acceptance of changes no longer installed.
func verifyDelivery(a audit, commit string, r release, contains func(string, string) bool) audit {
	if a.Stage != "accepted" && a.Stage != "acceptance_pending" {
		return a
	}
	if r.Inventory.Binary != "matched" || r.Inventory.OtherFiles != 0 {
		a.Missing = append(a.Missing, "installed_extras")
		a.Stage = "release_pending"
	}
	for _, ref := range []struct{ name, base string }{{"tracking", r.Tracking.Base}, {"installed", r.Installed.Base}} {
		if commit == "" || ref.base == "" || !contains(commit, ref.base) {
			a.Missing = append(a.Missing, ref.name)
			a.Stage = "release_pending"
		}
	}
	return a
}

func auditBoard(dir string, b autopilot.Board, r release, at time.Time) map[string]audit {
	root, e := os.OpenRoot(dir)
	if e == nil {
		defer root.Close()
	}
	commits := map[string]string{}
	results := map[string]audit{}
	for _, w := range b.Items {
		if _, seen := commits[w.Commit]; !seen && w.Commit != "" {
			full, err := git("rev-parse", "--verify", w.Commit+"^{commit}")
			if err == nil {
				if _, err = git("merge-base", "--is-ancestor", full, r.Head); err == nil {
					commits[w.Commit] = full
				}
			}
		}
		full := commits[w.Commit]
		results[w.ID] = verifyDelivery(checkEvidence(root, w, full, at), full, r, func(sha, ref string) bool {
			_, err := git("merge-base", "--is-ancestor", sha, ref)
			return err == nil
		})
	}
	return results
}
