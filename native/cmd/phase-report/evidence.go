package main

import (
	"ai-org/native/extensions/autopilot"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Records are local attestations. Checking the scope and immutable git
// revision does not authenticate their author or enact a release.
type evidence struct {
	DisplayOffAt                        *time.Time `json:",omitempty"`
	NextCandidates                      *int       `json:",omitempty"`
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

// Development evidence is keyed to the audited commit, even for deferred
// work. The lists do not authorize execution, publication or acceptance.
type developmentChecks struct {
	MajorOpen             []string       `json:",omitempty"`
	NextCandidates        map[string]int `json:",omitempty"`
	Commit                string
	Verified, Outstanding []string
}

type audit struct {
	Development *developmentChecks `json:",omitempty"`
	Stage       string
	Missing     []string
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

func validateRecord(root *os.Root, item, commit, kind string, at time.Time, latest *time.Time) (evidence, bool) {
	if root == nil {
		return evidence{}, false
	}
	path := item + "-" + commit + "-" + kind + ".json"
	st, e := root.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
		return evidence{}, false
	}
	f, e := root.Open(path)
	if e != nil {
		return evidence{}, false
	}
	defer f.Close()
	var r evidence
	raw, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil || len(raw) > 32768 || !uniqueFields(raw) {
		return evidence{}, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF || r.Item != item || r.Commit != commit || r.Kind != kind || r.Recorded.IsZero() || r.Recorded.After(at) || strings.TrimSpace(r.Summary) == "" {
		return evidence{}, false
	}
	review := kind == "claude" || kind == "gemini"
	if review && (r.Result == "major" || r.MajorAt != nil && (r.Result != "pass" || !r.resolved())) {
		// Keep the unresolved observation in the end-of-report drift check.
		return r, false
	}
	if r.NextCandidates != nil && (!review || *r.NextCandidates < 0) {
		return evidence{}, false
	}
	if r.Result != "pass" || !r.resolved() {
		return evidence{}, false
	}
	if (kind == "release" || kind == "acceptance") && r.Recorded.Before(*latest) {
		return evidence{}, false
	}
	if latest.Before(r.Recorded) {
		*latest = r.Recorded
	}
	return r, true
}

// A later correction by either reviewer supersedes earlier tests and
// reviews. Filing an older recheck later cannot refresh that review.
func outdated(records map[string]evidence, kind string) bool {
	r, ok := records[kind]
	if !ok || (kind != "tests" && kind != "claude" && kind != "gemini") {
		return false
	}
	observed := r.Recorded
	if r.RecheckedAt != nil {
		observed = *r.RecheckedAt
	}
	for _, record := range records {
		if record.CorrectedAt != nil && !observed.After(*record.CorrectedAt) {
			return true
		}
	}
	return false
}

func checkEvidence(root *os.Root, w autopilot.Work, commit string, at time.Time) audit {
	a, _ := readEvidence(root, w, commit, at)
	return a
}

func readEvidence(root *os.Root, w autopilot.Work, commit string, at time.Time) (audit, map[string]evidence) {
	a := audit{}
	if !regexp.MustCompile("^[0-9a-f]{40}$").MatchString(commit) || w.Commit == "" || !strings.HasPrefix(commit, w.Commit) {
		return audit{Stage: "unverified_commit", Missing: []string{"commit"}}, nil
	}
	off := w.HasOffReview()
	var latest time.Time
	records := map[string]evidence{}
	checks := []struct {
		kind  string
		claim *bool
	}{
		{"criteria", &w.Criteria}, {"tests", &w.Tests}, {"claude", &w.Claude}, {"gemini", &w.Gemini}, {"display-off", &off}, {"release", &w.Released}, {"acceptance", &w.Accepted},
	}
	for _, check := range checks {
		review := check.kind == "claude" || check.kind == "gemini"
		if !*check.claim && !review {
			continue
		}
		limit := latest
		record, ok := validateRecord(root, w.ID, commit, check.kind, at, &limit)
		if !ok && record.Kind != "" {
			records["major_"+check.kind] = record
			continue
		}
		if check.kind == "display-off" {
			_, major := records["major_gemini"]
			if !ok || major || record.Recorded.Before(latest) {
				continue
			}
			if _, err := root.Lstat(w.ID + "-" + commit + "-gemini.json"); !os.IsNotExist(err) {
				continue
			}
		}
		if off && ok && (check.kind == "release" || check.kind == "acceptance") {
			stamp := record.DisplayOffAt
			if stamp == nil || stamp.Before(latest) || stamp.After(record.Recorded) || record.Recorded.Sub(*stamp) > time.Minute {
				continue
			}
		}
		if ok && *check.claim {
			records[check.kind] = record
			latest = limit
		}
	}
	for _, check := range checks {
		_, valid := records[check.kind]
		if *check.claim && (!valid || outdated(records, check.kind)) {
			*check.claim = false
			a.Missing = append(a.Missing, check.kind)
		}
	}
	if !off {
		w.OffReviewCommit = ""
	}
	a.Development = &developmentChecks{Commit: commit}
	for _, check := range checks {
		switch check.kind {
		case "criteria", "tests", "claude", "gemini", "display-off":
			if (check.kind == "gemini" && off) || (check.kind == "display-off" && !off) {
				continue
			}
			dest := &a.Development.Outstanding
			if *check.claim {
				dest = &a.Development.Verified
			}
			*dest = append(*dest, check.kind)
		}
	}
	for _, kind := range []string{"claude", "gemini"} {
		r, major := records["major_"+kind]
		if major {
			a.Development.MajorOpen = append(a.Development.MajorOpen, kind)
		} else {
			r = records[kind]
		}
		if r.NextCandidates != nil && *r.NextCandidates >= 0 && (major || !outdated(records, kind)) {
			if a.Development.NextCandidates == nil {
				a.Development.NextCandidates = map[string]int{}
			}
			a.Development.NextCandidates[kind] = *r.NextCandidates
		}
	}
	a.Stage = w.Stage(at)
	return a, records
}

// A local tracking ref is only a consistency check, never proof of a live
// remote. Rollback must invalidate acceptance of changes no longer installed.
func verifyDelivery(a audit, commit string, r release, contains func(string, string) bool) audit {
	if a.Stage != "accepted" && a.Stage != "acceptance_pending" {
		return a
	}
	if r.Inventory.Binary != "matched" || r.Inventory.OtherFiles != 0 || (r.Inventory.CacheFiles > 0 && r.Inventory.Cache != "matched") {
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

type evidenceSnapshot struct {
	work    autopilot.Work
	commit  string
	records map[string]evidence
}

// Reopen the directory and recheck the actual accepted records, not just
// their aggregate stage. No Git lookups or raw review data in the report.
func stableEvidence(dir string, snapshots []evidenceSnapshot, at time.Time) bool {
	root, e := os.OpenRoot(dir)
	if e == nil {
		defer root.Close()
	}
	for _, s := range snapshots {
		_, latest := readEvidence(root, s.work, s.commit, at)
		if !reflect.DeepEqual(s.records, latest) {
			return false
		}
	}
	return true
}

func auditBoard(dir string, b autopilot.Board, r release, at time.Time) (map[string]audit, []evidenceSnapshot) {
	var snapshots []evidenceSnapshot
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
		a, records := readEvidence(root, w, full, at)
		snapshots = append(snapshots, evidenceSnapshot{w, full, records})
		results[w.ID] = verifyDelivery(a, full, r, func(sha, ref string) bool {
			_, err := git("merge-base", "--is-ancestor", sha, ref)
			return err == nil
		})
	}
	return results, snapshots
}
