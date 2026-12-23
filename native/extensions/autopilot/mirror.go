package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
)

const caseJournal = "autopilot.jsonl"

// Both guards are held when writing the daily start. There is no rollback:
// a partial result blocks dispatch and remains available for reconciliation.
func appendBoth(root, cases *os.Root, id, run, name string, old, row, start []byte, check func() bool) error {
	if !caseID.MatchString(id) || !stepID.MatchString(run) {
		return ErrBlocked
	}
	st, err := cases.Lstat(id)
	if err != nil || !st.IsDir() {
		return ErrBlocked
	}
	folder, err := cases.OpenRoot(id)
	if err != nil {
		return ErrBlocked
	}
	defer folder.Close()
	same := func() bool {
		current, e := cases.Lstat(id)
		opened, err := folder.Stat(".")
		return err == nil && e == nil && current.IsDir() && os.SameFile(st, current) && os.SameFile(st, opened)
	}
	if !same() || !safeJournal(folder, caseJournal) {
		return ErrBlocked
	}
	before, e := read(folder, caseJournal, "")
	if e != nil || len(before)+len(row) > 8<<20 || !acceptRecord(before, id, run, start) {
		return ErrBlocked
	}
	unchanged := func() bool {
		data, e := read(folder, caseJournal, "")
		return e == nil && bytes.Equal(before, data) && same() && safeJournal(folder, caseJournal)
	}
	if err = appendStart(folder, caseJournal, before, row, func() bool {
		return appendStart(root, name, old, row, func() bool { return check() && unchanged() }) == nil && unchanged()
	}); err != nil {
		return err
	}
	daily, e := read(root, name, "")
	if e != nil || !same() || !bytes.Equal(daily, append(old, row...)) {
		return ErrBlocked
	}
	return nil
}

func safeJournal(folder *os.Root, name string) bool {
	st, e := folder.Lstat(name)
	if os.IsNotExist(e) {
		return true
	}
	if e != nil || !st.Mode().IsRegular() {
		return false
	}
	f, e := folder.Open(name)
	if e != nil {
		return false
	}
	defer f.Close()
	info, e := f.Stat()
	return e == nil && os.SameFile(info, st) && singleLink(f)
}

func acceptRecord(data []byte, id, run string, start []byte) bool {
	found := false
	if len(data) != 0 && data[len(data)-1] != '\n' {
		return false
	}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r record
		if !uniqueObject(line) || json.Unmarshal(line, &r) != nil || r.Case != id {
			return false
		}
		if r.Run == run {
			if start == nil || found || !bytes.Equal(bytes.TrimSpace(line), start) {
				return false
			}
			found = true
		}
	}
	return found == (start != nil)
}
