package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/releasejournal"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var invalid = errors.New("release checks failed")
var busy = errors.New("busy or uncertain; release blocked")
var tagRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$`)
var caseRE = regexp.MustCompile(`^case-[a-f0-9]{32}$`)

type release struct {
	Data, Base, From, To, Revision, Binary, PriorBinary string
	OffReview                                           *offReview
	Tests, Claude, Gemini                               bool
	Preserve                                            []string
}

func plain(p string, dir bool) bool {
	s, e := os.Lstat(p)
	return e == nil && (dir && s.IsDir() || !dir && s.Mode().IsRegular())
}
func (r release) pointer() string { return filepath.Join(r.Data, "ai-org-home.txt") }
func (r release) current() (string, error) {
	if !plain(r.pointer(), false) {
		return "", invalid
	}
	b, e := os.ReadFile(r.pointer())
	v := strings.TrimSpace(string(b))
	t := filepath.Base(v)
	if e != nil || !tagRE.MatchString(t) || filepath.Join(r.Base, t) != v || !plain(v, true) {
		return "", invalid
	}
	return t, nil
}
func replace(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".switch-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil || ce != nil {
		return invalid
	}
	return os.Rename(f.Name(), path)
}
func cases(root string) ([]string, error) {
	list, e := os.ReadDir(root)
	if e != nil {
		return nil, e
	}
	var names []string
	for _, d := range list {
		if !strings.HasPrefix(d.Name(), "case-") {
			continue
		}
		if !caseRE.MatchString(d.Name()) || !d.IsDir() {
			return nil, invalid
		}
		names = append(names, d.Name())
	}
	if len(names) == 0 {
		return nil, invalid
	}
	return names, nil
}
func gate(root string, names []string, fn func() error) error {
	if len(names) == 0 {
		return fn()
	}
	s, e := casestore.Open(root, names[0])
	if e != nil {
		return e
	}
	defer s.Close()
	return s.WithLock(func() error {
		if _, e := s.Read("owner.json"); !errors.Is(e, fs.ErrNotExist) {
			return busy
		}
		return gate(root, names[1:], fn)
	})
}

var markReleaseLock = syscall.NewLazyDLL("kernel32.dll").NewProc("SetFileInformationByHandle")

// Only remove the record through its original handle after fn returns.
// A panic or abrupt termination leaves the lock for manual reconciliation.
func exclusive(path string, fn func() error) (result error) {
	name, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return invalid
	}
	const deleteAccess = 0x10000
	h, e := syscall.CreateFile(name, syscall.GENERIC_WRITE|deleteAccess, 0, nil, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return busy
	}
	defer func() {
		if syscall.CloseHandle(h) != nil {
			result = errors.Join(result, busy)
		}
	}()
	result = fn()
	const fileDispositionInfo = 4
	remove := uint32(1)
	ok, _, _ := markReleaseLock.Call(uintptr(h), fileDispositionInfo, uintptr(unsafe.Pointer(&remove)), unsafe.Sizeof(remove))
	if ok == 0 {
		return errors.Join(result, busy)
	}
	return result
}
func (r release) idle(fn func() error) error {
	root := filepath.Join(r.Data, "cases")
	names, e := cases(root)
	if e != nil {
		return e
	}
	return gate(root, names, func() error {
		again, e := cases(root)
		if e != nil || !slices.Equal(names, again) {
			return busy
		}
		if e := r.quiet(); e != nil {
			return e
		}
		return fn()
	})
}

// quiet requires the operator's stop and no reservation. The scheduler reserves
// first and looks for the stop and the switch records afterwards.
func (r release) quiet() error {
	if !plain(filepath.Join(r.Data, "autopilot", "STOP"), false) {
		return errors.New("autopilot stop required; release blocked")
	}
	for _, p := range []string{"autopilot/LOCK", "autopilot/LOCK-2", "autopilot/LOCK-3", "relay/LOCK"} {
		if _, e := os.Lstat(filepath.Join(r.Data, p)); !errors.Is(e, fs.ErrNotExist) {
			return busy
		}
	}
	return nil
}

type entry = releasejournal.Entry

func blocked(base string) bool {
	return !absent(filepath.Join(base, "release-pending.json")) || releasejournal.Blocked(base)
}

func (r release) record(result, changes string) error {
	f, e := os.OpenFile(filepath.Join(r.Base, "release-history.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = json.NewEncoder(f).Encode(entry{At: time.Now().UTC(), From: r.From, To: r.To, Revision: r.Revision, Result: result, Changes: changes}); e != nil {
		return e
	}
	return f.Sync()
}
func (r release) switchVersion(check func(string) error, changes string) error {
	if blocked(r.Base) {
		return busy
	}
	old, e := os.ReadFile(r.pointer())
	if e != nil {
		return e
	}
	version, e := r.current()
	if e != nil || version != r.From || r.To == r.From || !tagRE.MatchString(r.To) {
		return invalid
	}
	if check(r.From) != nil || check(r.To) != nil {
		return invalid
	}
	pending := filepath.Join(r.Base, "release-pending.json")
	f, e := os.OpenFile(pending, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return busy
	}
	e = json.NewEncoder(f).Encode(entry{At: time.Now().UTC(), From: r.From, To: r.To, Revision: r.Revision, Result: "pending", Changes: changes})
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil || ce != nil {
		return invalid
	}
	// Look again now that a start can see the record. Nothing has changed yet.
	if e = r.quiet(); e != nil {
		return errors.Join(e, os.Remove(pending))
	}
	if r.OffReview != nil {
		if !r.reviewOK(displayState) {
			return errors.Join(invalid, os.Remove(pending))
		}
		changes += " [display=off; Claude only; open major=0]"
	}
	if e = r.record("begin", changes); e != nil {
		return e
	}
	newBytes := []byte(filepath.Join(r.Base, r.To) + "\r\n")
	same := func(b []byte) bool { v, e := os.ReadFile(r.pointer()); return e == nil && bytes.Equal(v, b) }
	if replace(filepath.Join(r.Base, "release-previous.txt"), []byte(r.From)) != nil {
		return invalid
	}
	if !same(old) || replace(r.pointer(), newBytes) != nil {
		return invalid
	}
	if same(newBytes) && check(r.To) == nil && (r.OffReview == nil || r.reviewOK(displayState)) && same(newBytes) && r.record("activated", changes) == nil {
		return os.Remove(pending)
	}
	if !same(newBytes) || replace(r.pointer(), old) != nil || !same(old) || check(r.From) != nil {
		r.record("manual-intervention", changes)
		return errors.New("rollback unconfirmed; inspect pointer")
	}
	if r.record("restored", changes) != nil {
		return errors.New("restored but audit failed")
	}
	if e = os.Remove(pending); e != nil {
		return e
	}
	return errors.New("post-check failed; previous release restored")
}

// confirmRecovery only attests an operator's restoration. Never move the pointer
// or clear STOP. A retry after a cleanup failure must match the same record.
func (r release) confirmRecovery(check func(string) error) error {
	return exclusive(filepath.Join(r.Base, "release.lock"), func() error {
		return r.idle(func() error {
			pending := filepath.Join(r.Base, "release-pending.json")
			inspect := func() (entry, bool, error) {
				last, err := releasejournal.Last(r.Base)
				current, e := r.current()
				if err != nil || e != nil || current != r.From || !plain(filepath.Join(r.Base, "release-previous.txt"), false) || previous(r.Base) != r.From || !last.Same(entry{From: r.From, To: r.To, Revision: r.Revision}) {
					return entry{}, false, invalid
				}
				exists := !absent(pending)
				if !last.Open() && !(exists && (last.Result == "recovered" || last.Result == "restored")) {
					return entry{}, false, invalid
				}
				if exists {
					if !plain(pending, false) {
						return entry{}, false, invalid
					}
					b, e := os.ReadFile(pending)
					p, err := releasejournal.Parse(b)
					// Older releases appended the display note after writing pending.
					if e != nil || err != nil || p.Result != "pending" || !p.Same(last) || p.At.After(last.At) ||
						(p.Changes != last.Changes && p.Changes+" [display=off; Claude only; open major=0]" != last.Changes) {
						return entry{}, false, invalid
					}
				}
				return last, exists, nil
			}
			before, exists, err := inspect()
			if err != nil || check(r.From) != nil || check(r.To) != nil {
				return invalid
			}
			after, still, err := inspect()
			if err != nil || before != after || exists != still || r.quiet() != nil {
				return invalid
			}
			if before.Open() {
				if err := r.record("recovered", before.Changes); err != nil {
					return err
				}
			}
			if exists {
				return os.Remove(pending)
			}
			return nil
		})
	})
}
