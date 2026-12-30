package autopilot

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// ErrNothing reports that there is no stop to resume or no hold to release.
var ErrNothing = errors.New("autopilot: nothing to release")

const stampLayout = "2006-01-02T15:04:05"

// processCreated reports when a running process was created. The time is zero
// if it cannot be read. Anything uncertain counts as running.
func processCreated(pid int) (time.Time, bool) {
	const queryLimited, invalidParameter, stillActive = 0x1000, syscall.Errno(87), 259
	if pid <= 0 {
		return time.Time{}, false
	}
	h, e := syscall.OpenProcess(queryLimited, false, uint32(pid))
	if e != nil {
		return time.Time{}, !errors.Is(e, invalidParameter) // No such process.
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if syscall.GetExitCodeProcess(h, &code) == nil && code != stillActive {
		return time.Time{}, false
	}
	var created, exit, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &created, &exit, &kernel, &user) != nil {
		return time.Time{}, true
	}
	return time.Unix(0, created.Nanoseconds()), true
}

// lockAlive reports whether the process that wrote LOCK may still be running.
// started is its creation time as a Windows file time.
func lockAlive(pid int, started json.RawMessage) bool {
	created, alive := processCreated(pid)
	want, e := strconv.ParseUint(string(started), 10, 64)
	if !alive || created.IsZero() || e != nil {
		return alive
	}
	have := syscall.NsecToFiletime(created.UnixNano())
	return want == uint64(have.HighDateTime)<<32|uint64(have.LowDateTime)
}

func stoppedRelays(root *os.Root) []string {
	var d struct {
		Relays []string `json:"relay_stops"`
	}
	raw, e := read(root, "STOP", "")
	if e != nil || json.Unmarshal(raw, &d) != nil {
		return nil
	}
	return slices.DeleteFunc(d.Relays, func(id string) bool { return !caseID.MatchString(id) })
}

// Stop places the global stop first, then asks a relay that is still running
// to stop. Relays stopped earlier stay listed, so one resume clears them all.
// On an error the global stop may already be in force; it is never undone.
func Stop(root, cases *os.Root, now func() time.Time) ([]string, error) {
	if root == nil || now == nil {
		return nil, ErrBlocked
	}
	placed := stoppedRelays(root)
	save := func() error {
		raw, e := json.Marshal(map[string]any{"at": now().Format(stampLayout), "relay_stops": append([]string{}, placed...)})
		if e != nil {
			return e
		}
		return root.WriteFile("STOP", raw, 0600)
	}
	if e := save(); e != nil {
		return nil, e
	}
	var failed error
	for _, name := range slots {
		var l struct {
			Case    string
			PID     int
			Started json.RawMessage
		}
		raw, e := read(root, name, "")
		if e != nil || len(raw) == 0 || json.Unmarshal(raw, &l) != nil || !caseID.MatchString(l.Case) {
			continue // No identifiable run. The global stop holds.
		}
		ours, e := stopRelay(cases, l.Case, now, func() bool { return lockAlive(l.PID, l.Started) })
		if ours && !slices.Contains(placed, l.Case) {
			placed = append(placed, l.Case)
		}
		failed = errors.Join(failed, e) // The other runs must stop all the same.
	}
	return placed, errors.Join(failed, save())
}

// stopRelay asks the relay of one run to stop and reports whether it placed the request.
func stopRelay(cases *os.Root, id string, now func() time.Time, alive func() bool) (bool, error) {
	if cases == nil {
		return false, ErrBlocked
	}
	folder, e := cases.OpenRoot(id)
	if e != nil {
		return false, ErrBlocked
	}
	defer folder.Close()
	if !alive() && !present(folder, "relay/RUNNING") {
		return false, nil
	}
	if e = folder.MkdirAll("relay", 0700); e != nil {
		return false, e
	}
	f, e := folder.OpenFile("relay/STOP", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(e, os.ErrExist) {
		return false, nil // Someone else's stop is not ours to clear later.
	}
	if e != nil {
		return false, e
	}
	_, e = f.WriteString(now().Format(stampLayout))
	return true, errors.Join(e, f.Close())
}

// Resume clears only the relay stops that Stop placed, then the global stop.
// On a failure the global stop remains.
func Resume(root, cases *os.Root) ([]string, error) {
	if root == nil || cases == nil || switching(root) {
		return nil, ErrBlocked
	}
	if !present(root, "STOP") {
		return nil, ErrNothing
	}
	placed := stoppedRelays(root)
	for _, id := range placed {
		if e := cases.Remove(id + "/relay/STOP"); e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	return placed, root.Remove("STOP")
}

// ReleaseHold records the release in both journals before removing the hold,
// so a failure leaves the case held.
func ReleaseHold(root, cases *os.Root, id, note string, now func() time.Time) error {
	return journalTurn(root, func() error { return releaseHold(root, cases, id, note, now) })
}

func releaseHold(root, cases *os.Root, id, note string, now func() time.Time) error {
	if root == nil || cases == nil || now == nil || !caseID.MatchString(id) {
		return ErrBlocked
	}
	name := "holds/" + id + ".json"
	if st, e := root.Lstat(name); errors.Is(e, os.ErrNotExist) {
		return ErrNothing
	} else if e != nil || !st.Mode().IsRegular() {
		return ErrBlocked
	}
	raw, e := read(root, name, "")
	if e != nil {
		return ErrBlocked
	}
	previous := json.RawMessage(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	if !json.Valid(previous) {
		previous, _ = json.Marshal(map[string]string{"case": id, "reason": "保留の記録を読めませんでした"})
	}
	if r := []rune(note); len(r) > 2000 {
		note = string(r[:2000])
	}
	at := now()
	day := at.Format("2006-01-02")
	row, e := json.Marshal(map[string]any{"event": "release_hold", "day": day, "at": at.Format(stampLayout), "case": id, "previous": previous, "note": note})
	if e != nil || root.MkdirAll("runs", 0700) != nil {
		return ErrBlocked
	}
	daily := "runs/" + day + ".jsonl"
	old, e := read(root, daily, "")
	if e != nil || len(old) > 0 && old[len(old)-1] != '\n' || len(old)+len(row)+1 > 8<<20 {
		return ErrBlocked
	}
	unchanged := func() bool {
		b, e := read(root, name, "")
		return e == nil && bytes.Equal(b, raw)
	}
	// The row has no run. A fresh ID only satisfies the journal's identity check.
	var nonce [12]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return ErrBlocked
	}
	if e = appendBoth(root, cases, id, "release-"+hex.EncodeToString(nonce[:]), daily, old, append(row, '\n'), nil, unchanged); e != nil {
		return e
	}
	if !unchanged() {
		return ErrBlocked // A new hold was placed meanwhile.
	}
	return root.Remove(name)
}
