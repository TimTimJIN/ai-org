package casestore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

var draftID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Publish only a fully staged directory or draft. Both directories are
// trusted installation roots. Pin the parent and forbid a redirected inbox.
func pinRoot(path string) (string, syscall.Handle, error) {
	if !filepath.IsAbs(path) {
		return "", 0, ErrUnsafe
	}
	parent, e := finalPathOf(filepath.Dir(path))
	if e != nil {
		return "", 0, e
	}
	root := filepath.Join(parent, filepath.Base(path))
	h, e := (&Store{}).openChecked(root, true, accessListDirectory|accessReadAttributes, shareRW, syscall.OPEN_EXISTING)
	return root, h, e
}

func ReadDraft(cases, id string) ([]byte, error) {
	if !draftID.MatchString(id) {
		return nil, ErrName
	}
	root, h, e := pinRoot(filepath.Join(filepath.Dir(cases), "inbox"))
	if e != nil {
		return nil, e
	}
	defer syscall.CloseHandle(h)
	return (&Store{}).readFile(filepath.Join(root, id+".json"))
}

func PublishDraft(cases, id string, raw []byte) error {
	if !draftID.MatchString(id) || !filepath.IsAbs(cases) {
		return ErrName
	}
	if len(raw) > MaxBytes {
		return ErrTooLarge
	}
	path := filepath.Join(filepath.Dir(cases), "inbox")
	if e := os.Mkdir(path, 0700); e != nil && !errors.Is(e, os.ErrExist) {
		return e
	}
	return publishJSON(path, id+".json", raw)
}

// PublishTerminal publishes a worker's immutable restart evidence.
func PublishTerminal(dir, id string, raw []byte) error {
	if !draftID.MatchString(id) || !filepath.IsAbs(dir) {
		return ErrName
	}
	if len(raw) > 16384 {
		return ErrTooLarge
	}
	return publishJSON(dir, "terminal-"+id+".json", raw)
}

func publishJSON(path, name string, raw []byte) error {
	root, h, e := pinRoot(path)
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(h)
	var nonce [16]byte
	rand.Read(nonce[:])
	tmp := filepath.Join(root, "."+hex.EncodeToString(nonce[:])+".tmp")
	file, e := (&Store{}).openFileChecked(tmp, syscall.GENERIC_WRITE|accessDelete|accessReadAttributes|accessSynchronize, 0, syscall.CREATE_NEW)
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(file)
	if _, e = (handleWriter{file}).Write(raw); e == nil {
		e = syscall.FlushFileBuffers(file)
	}
	if e == nil {
		e = renameRelative(file, h, name, false)
	}
	if e != nil {
		setDisposition(file)
	}
	return e
}

// PublishCase never overwrites an existing case. All filenames are fixed.
func PublishCase(cases, id string, task, roles, guide, status, claude []byte) error {
	if !caseIDPattern.MatchString(id) {
		return ErrName
	}
	if e := checkTask(task, id); e != nil {
		return e
	}
	files := map[string][]byte{"TASK.json": task, "ROLES.json": roles, "AGENTS.md": guide, "STATUS.md": status, "CLAUDE.md": claude}
	return publishDirectory(cases, id, ".draft-", []string{"outputs", "feedback"}, files, MaxBytes)
}

// The caller validates every leaf name. Flush all files before a single
// no-replace rename, with both the parent and staging directory pinned.
func publishDirectory(parent, id, prefix string, folders []string, files map[string][]byte, limit int) error {
	root, h, e := pinRoot(parent)
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(h)
	stage, e := os.MkdirTemp(root, prefix)
	if e != nil {
		return e
	}
	dir, e := (&Store{}).openChecked(stage, true, accessListDirectory|accessReadAttributes|accessDelete, shareRW, syscall.OPEN_EXISTING)
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(dir)
	// Only remove our own staging entries on a failed publish.
	var created []string
	published := false
	defer func() {
		if !published {
			for _, name := range created {
				_ = os.Remove(filepath.Join(stage, name))
			}
			setDisposition(dir)
		}
	}()
	for _, name := range folders {
		if e = os.Mkdir(filepath.Join(stage, name), 0700); e != nil {
			return e
		}
		created = append(created, name)
	}
	for name, b := range files {
		if limit > 0 && len(b) > limit {
			return ErrTooLarge
		}
		f, e := os.OpenFile(filepath.Join(stage, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		created = append(created, name)
		if _, e = f.Write(b); e == nil {
			e = f.Sync()
		}
		if err := f.Close(); e == nil {
			e = err
		}
		if e != nil {
			return e
		}
	}
	e = renameRelative(dir, h, id, false)
	published = e == nil
	return e
}

func (s *Store) SourceText(name string) ([]byte, error) {
	_, f, e := s.OpenSource(name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if len(b) > MaxBytes {
		return nil, ErrTooLarge
	}
	return b, e
}
