// Package releasejournal reads the append-only promote journal.
package releasejournal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode/utf8"
)

type Entry struct {
	At                                  time.Time
	From, To, Revision, Result, Changes string
}

func (e Entry) Same(other Entry) bool {
	return e.From == other.From && e.To == other.To && e.Revision == other.Revision
}

var tag = regexp.MustCompile("^v[0-9]+\\.[0-9]+\\.[0-9]+(-rc\\.[0-9]+)?$")
var commit = regexp.MustCompile("^[0-9a-f]{40}$")
var invalid = errors.New("invalid release journal")

func Parse(b []byte) (Entry, error) {
	var e Entry
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if !utf8.Valid(b) || d.Decode(&e) != nil || d.Decode(new(any)) != io.EOF || e.At.IsZero() || !tag.MatchString(e.From) || !tag.MatchString(e.To) || e.From == e.To || !commit.MatchString(e.Revision) {
		return Entry{}, invalid
	}
	// Reject duplicate keys, including conflicting results.
	d = json.NewDecoder(bytes.NewReader(b))
	d.Token()
	seen := map[string]bool{}
	for d.More() {
		k, _ := d.Token()
		name := k.(string)
		var value *string
		if seen[name] || d.Decode(&value) != nil || value == nil {
			return Entry{}, invalid
		}
		seen[name] = true
	}
	for _, key := range []string{"At", "From", "To", "Revision", "Result", "Changes"} {
		if !seen[key] {
			return Entry{}, invalid
		}
	}
	if len(seen) != 6 {
		return Entry{}, invalid
	}
	return e, nil
}

func (e Entry) Open() bool { return e.Result == "begin" || e.Result == "manual-intervention" }

// Last ignores preparation and outer failure reports, which can follow
// an unconfirmed rollback. A torn final line must never be appended to.
func Last(base string) (Entry, error) {
	path := filepath.Join(base, "release-history.jsonl")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Entry{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return Entry{}, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return Entry{}, err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	var last Entry
	for {
		b, err := reader.ReadBytes('\n')
		if err == io.EOF && len(b) == 0 {
			return last, nil
		}
		if err != nil {
			return Entry{}, invalid
		}
		e, err := Parse(b)
		if err != nil {
			return Entry{}, err
		}
		if last, err = last.Then(e); err != nil {
			return Entry{}, err
		}
	}
}

// Then returns the last switch record after e follows it, or an error
// if e cannot follow. A writer asks before it appends.
func (last Entry) Then(e Entry) (Entry, error) {
	switch e.Result {
	case "prepared", "preparation-failed", "activation-failed", "routine-preparation-failed", "routine-tests-failed", "routine-deferred":
		return last, nil
	case "begin":
		if last.Open() {
			return Entry{}, invalid
		}
	case "manual-intervention", "activated", "restored", "recovered":
		if !last.Open() || !last.Same(e) || last.Result == "manual-intervention" && e.Result != "recovered" {
			return Entry{}, invalid
		}
	default:
		return Entry{}, invalid
	}
	return e, nil
}

func Blocked(base string) bool {
	last, err := Last(base)
	return err != nil || last.Open()
}
