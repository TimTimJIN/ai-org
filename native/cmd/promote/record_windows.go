package main

import (
	"ai-org/native/internal/releasejournal"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Replaced only by tests.
var writeRecord = func(f *os.File, b []byte) error {
	if _, e := f.Write(b); e != nil {
		return e
	}
	return f.Sync()
}

// publish creates path whole or not at all, and never replaces a file. A stop
// here leaves at most a temporary file, which nothing reads.
func publish(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".switch-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = errors.Join(writeRecord(f, b), f.Close()); e != nil {
		return e
	}
	from, e := syscall.UTF16PtrFromString(f.Name())
	if e != nil {
		return e
	}
	to, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	return syscall.MoveFile(from, to)
}

// openHistory lets others read but not write. Routine records are written
// without release.lock, so a short wait for another writer is normal.
func openHistory(path string) (*os.File, error) {
	name, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	for wait := 0; ; wait++ {
		h, e := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if e == nil {
			return os.NewFile(uintptr(h), path), nil
		}
		const sharingViolation = syscall.Errno(32)
		if e != sharingViolation || wait == 40 {
			return nil, e
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// record appends one whole line or leaves the history as it was. It refuses a
// line that would break the history, such as one after a torn line.
func (r release) record(result, changes string) error {
	path := filepath.Join(r.Base, "release-history.jsonl")
	next := entry{At: time.Now().UTC(), From: r.From, To: r.To, Revision: r.Revision, Result: result, Changes: changes}
	line, e := json.Marshal(next)
	if e != nil {
		return e
	}
	line = append(line, '\n')
	if absent(path) {
		if _, e = (entry{}).Then(next); e != nil {
			return e
		}
		if e = publish(path, line); e == nil || absent(path) {
			return e
		} // Another writer was first.
	}
	f, e := openHistory(path)
	if e != nil {
		return e
	}
	defer f.Close()
	last, e := releasejournal.Last(r.Base)
	if e != nil {
		return e
	}
	if _, e = last.Then(next); e != nil {
		return e
	}
	size, e := f.Seek(0, io.SeekEnd)
	if e != nil {
		return e
	}
	if e = writeRecord(f, line); e != nil {
		return errors.Join(e, f.Truncate(size), f.Sync())
	}
	return nil
}
