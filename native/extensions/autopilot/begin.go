package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

// BeginPending persists the scheduler's start before a runner may be
// dispatched. If either journal cannot be verified the pending state remains.
func BeginPending(root, cases *os.Root, id, run string, owner int, want Plan, now func() time.Time, available func(string) bool) (pos Position, err error) {
	err = journalTurn(root, func() (err error) {
		pos, err = beginPending(root, cases, id, run, owner, want, now, available)
		return
	})
	return
}

func beginPending(root, cases *os.Root, id, run string, owner int, want Plan, now func() time.Time, available func(string) bool) (Position, error) {
	if cases == nil || now == nil || available == nil {
		return Position{}, ErrBlocked
	}
	day := now().Format("2006-01-02")
	name := "runs/" + day + ".jsonl"
	old, err := read(root, name, "")
	if err != nil || len(old) > 0 && old[len(old)-1] != '\n' {
		return Position{}, ErrBlocked
	}
	var project string
	check := func() bool {
		if now().Format("2006-01-02") != day {
			return false
		}
		_, e := VerifyPending(root, id, run, owner, want, now, func(dir string) bool {
			project = dir
			return available(dir)
		})
		return e == nil
	}
	if !check() {
		return Position{}, ErrBlocked
	}
	lock, err := read(root, "LOCK", "")
	var l struct {
		At   string
		Day  string
		Case string
		Run  string `json:"run_id"`
		PID  int
	}
	if err != nil || !uniqueObject(lock) || json.Unmarshal(lock, &l) != nil || l.Day != day || l.Case != id || l.Run != run || l.PID != owner {
		return Position{}, ErrBlocked
	}
	stamp, err := time.Parse("2006-01-02T15:04:05", l.At)
	if err != nil || stamp.Format("2006-01-02") != day {
		return Position{}, ErrBlocked
	}
	config, err := read(root, "limits.json", "{}")
	limits, e := parseLimits(config)
	if err != nil || e != nil {
		return Position{}, ErrBlocked
	}
	row, err := json.Marshal(map[string]any{"event": "start", "step": want.Step, "day": day, "at": l.At, "run_id": run, "case": id, "project": project, "mode": "unattended", "minutes_cap": min(limits.Run, want.Budget), "skipped": []string{}})
	if err != nil || len(old)+len(row)+1 > 8<<20 {
		return Position{}, ErrBlocked
	}
	if err = root.MkdirAll("runs", 0700); err != nil {
		return Position{}, ErrBlocked
	}
	if st, e := root.Lstat("runs"); e != nil || !st.IsDir() {
		return Position{}, ErrBlocked
	}
	if err = appendBoth(root, cases, id, run, name, old, append(row, '\n'), nil, func() bool {
		if !check() {
			return false
		}
		for path, wantBytes := range map[string][]byte{name: old, "LOCK": lock, "limits.json": config} {
			fallback := ""
			if path == "limits.json" {
				fallback = "{}"
			}
			b, e := read(root, path, fallback)
			if e != nil || !bytes.Equal(b, wantBytes) {
				return false
			}
		}
		return true
	}); err != nil {
		return Position{}, err
	}
	return Position{Digest: want.Digest, Next: want.Next, Pending: run}, nil
}

// Serialise competing starts without replacing the journal. Other operations
// can append independently. A lost acknowledgement must not cause a retry.
func appendStart(root *os.Root, name string, old, row []byte, check func() bool) error {
	guard := name + ".starting"
	g, err := root.OpenFile(guard, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return ErrBlocked
	}
	st, e := g.Stat()
	if err = g.Close(); err != nil || e != nil {
		return ErrBlocked
	}
	owned := func() bool { v, e := root.Lstat(guard); return e == nil && v.Mode().IsRegular() && os.SameFile(st, v) }
	defer func() {
		if owned() {
			_ = root.Remove(guard)
		}
	}()
	if !check() || !owned() {
		return ErrBlocked
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return ErrBlocked
	}
	defer f.Close()
	fstat, err := f.Stat()
	named, e := root.Lstat(name)
	if err != nil || e != nil || !named.Mode().IsRegular() || !os.SameFile(fstat, named) || !singleLink(f) || fstat.Size() != int64(len(old)) {
		return ErrBlocked
	}
	if _, err = f.Write(row); err != nil || f.Sync() != nil {
		return ErrBlocked
	}
	latest, err := read(root, name, "")
	if err != nil || !bytes.Equal(latest, append(old, row...)) || !owned() {
		return ErrBlocked
	}
	return nil
}
