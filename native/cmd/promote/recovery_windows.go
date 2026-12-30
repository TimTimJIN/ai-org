package main

import (
	"ai-org/native/internal/releasejournal"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func refuse(reason string) error { return fmt.Errorf("%w: %s", invalid, reason) }

// remains is what an interrupted switch left behind.
type remains struct {
	last, pending     entry // Zero when there is none.
	current, previous string
}

// switchVersion adds the display note after it has written pending, so begin
// and later records may have it while pending does not.
func (s remains) sameAttempt() bool {
	return s.pending.Same(s.last) && (s.pending.Changes == s.last.Changes || s.pending.Changes+" [display=off; Claude only; open major=0]" == s.last.Changes)
}

func (r release) readRemains() (remains, error) {
	var s remains
	var e error
	if s.last, e = releasejournal.Last(r.Base); e != nil {
		return s, refuse("release-history.jsonl is broken or unreadable")
	}
	if s.current, e = r.current(); e != nil {
		// The shared entries do not read past a BOM, so it is not accepted here.
		if b, e := os.ReadFile(r.pointer()); e == nil && bytes.HasPrefix(b, []byte("\ufeff")) {
			return s, refuse("ai-org-home.txt starts with a BOM; save it as UTF-8 without one")
		}
		return s, refuse("ai-org-home.txt must hold the full path of an installed version under Base")
	}
	s.previous = previous(r.Base)
	path := filepath.Join(r.Base, "release-pending.json")
	if absent(path) {
		return s, nil
	}
	b, e := os.ReadFile(path)
	if e == nil && plain(path, false) {
		s.pending, e = releasejournal.Parse(b)
	} else {
		e = invalid
	}
	if e != nil || s.pending.Result != "pending" {
		return s, refuse("release-pending.json is broken or unreadable")
	}
	if !s.pending.Same(entry{From: r.From, To: r.To, Revision: r.Revision}) {
		return s, refuse("release-pending.json belongs to another manifest")
	}
	return s, nil
}

// unfinished accepts only the states that a stop in switchVersion can leave,
// after the person has selected the version that the history calls for.
func (r release) unfinished() (remains, error) {
	s, e := r.readRemains()
	if e != nil {
		return s, e
	}
	mine := s.last.Same(entry{From: r.From, To: r.To, Revision: r.Revision})
	left := s.pending != entry{}
	want := r.From
	switch {
	case s.last.Open():
		if !mine {
			return s, refuse("the unfinished record belongs to another manifest")
		}
		if left && !s.sameAttempt() {
			return s, refuse("release-pending.json does not match the unfinished record")
		}
		// After begin alone the previous version may not have been written yet.
		if s.last.Result != "begin" && s.previous != r.From {
			return s, refuse("release-previous.txt must name " + r.From)
		}
	case !left:
		return s, refuse("nothing is unfinished")
	case mine && s.last.Result == "activated":
		// The switch was completed. Only the clean-up is missing.
		want = r.To
		if !s.sameAttempt() || s.previous != r.From {
			return s, refuse("the completed switch does not match release-pending.json or release-previous.txt")
		}
	}
	// Otherwise the history is closed: the switch stopped before begin, or
	// after restored or recovered. Either way From is the selected version.
	if s.current != want {
		return s, refuse("ai-org-home.txt must select " + want)
	}
	return s, nil
}

// confirmRecovery only attests the version a person has selected. Never move the
// pointer or clear STOP. A retry after a clean-up failure is accepted again.
func (r release) confirmRecovery(check func(string) error) error {
	return exclusive(filepath.Join(r.Base, "release.lock"), func() error {
		return r.idle(func() error {
			before, e := r.unfinished()
			if e != nil {
				return e
			}
			for _, tag := range []string{r.From, r.To} {
				if e := check(tag); e != nil {
					return errors.Join(refuse("the installed "+tag+" did not pass its checks"), e)
				}
			}
			after, e := r.unfinished()
			if e != nil {
				return e
			}
			if before != after {
				return refuse("the records changed during the checks")
			}
			if e := r.quiet(); e != nil {
				return e
			}
			if before.last.Open() {
				if before.previous != r.From {
					if e := replace(filepath.Join(r.Base, "release-previous.txt"), []byte(r.From)); e != nil {
						return e
					}
				}
				if e := r.record("recovered", before.last.Changes); e != nil {
					return e
				}
			}
			if before.pending != (entry{}) {
				return os.Remove(filepath.Join(r.Base, "release-pending.json"))
			}
			return nil
		})
	})
}
