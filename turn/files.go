package turn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf8"
)

type files struct {
	lstat  func(string) (os.FileInfo, error)
	rename func(string, string) error
	read   func(string) ([]byte, error)
	sleep  func(time.Duration)
	apps   func() ([]byte, error)
}

func disk() files { return files{os.Lstat, os.Rename, os.ReadFile, time.Sleep, programs} }

// programs lists the running programs.
func programs() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "tasklist", "/fo", "csv", "/nh").Output()
}

// usable tells whether the Gemini app can be used: it is open and sending did not
// fail in the last 25 minutes, when gemini-app.ps1 leaves the skip file. If the
// programs cannot be listed, the case is offered as before.
func (f files) usable(skip string, now time.Time) bool {
	if info, err := f.lstat(skip); err == nil {
		if age := now.Sub(info.ModTime()); age >= 0 && age < 25*time.Minute {
			return false
		}
	}
	b, err := f.apps()
	b = bytes.ToLower(b)
	return err != nil || bytes.Contains(b, []byte(`"gemini.exe"`))
}

func (f files) exists(path string) bool {
	_, err := f.lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

// lock holds the first byte of the file for the whole command. Windows frees it
// when the process ends, so no lock is judged by its age or removed by another.
func (f files) lock(path string) *os.File {
	for i := 0; i <= 50; i++ {
		if h, err := guard(path); err == nil {
			return h
		}
		if i < 50 {
			f.sleep(200 * time.Millisecond)
		}
	}
	return nil
}

func encode(v any, indent bool) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if indent {
		e.SetIndent("", " ")
	}
	err := e.Encode(v)
	return b.Bytes(), err
}

func decode(b []byte, v any) error {
	if !utf8.Valid(b) || !json.Valid(b) {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

func (f files) load(path string, v any) error {
	b, err := f.read(path)
	if errors.Is(err, os.ErrNotExist) && !f.exists(path) {
		return nil
	}
	if err != nil {
		return err
	}
	return decode(b, v)
}

func stage(path string, b []byte) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".turn-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(b)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// replace waits up to two seconds for a reader. The app's page reads these files
// without the lock, and Windows refuses the replacement while one is open.
func (f files) replace(src, dst string) error {
	const sharing = syscall.Errno(32)
	for i := 0; ; i++ {
		err := f.rename(src, dst)
		if err == nil || i == 39 || !errors.Is(err, os.ErrPermission) && !errors.Is(err, sharing) {
			return err
		}
		f.sleep(50 * time.Millisecond)
	}
}

type change struct {
	path  string
	value any
}

// Publish staged files in order, appending the log last.
func (f files) save(logPath string, log row, changes ...change) error {
	type entry struct{ path, tmp, backup string }
	var entries []entry
	for _, c := range changes {
		b, err := encode(c.value, true)
		if err != nil {
			return err
		}
		tmp, err := stage(c.path, b)
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		var backup string
		if f.exists(c.path) {
			info, err := f.lstat(c.path)
			if err != nil || !info.Mode().IsRegular() {
				return invalid
			}
			old, err := f.read(c.path)
			if err != nil {
				return err
			}
			backup, err = stage(c.path, old)
			if err != nil {
				return err
			}
			defer os.Remove(backup)
		}
		entries = append(entries, entry{c.path, tmp, backup})
	}
	var err error
	n := 0
	for _, e := range entries {
		if err = f.replace(e.tmp, e.path); err != nil {
			break
		}
		n++
	}
	if err == nil && log != nil {
		err = f.appendLog(logPath, log)
	}
	if err != nil {
		for i := n - 1; i >= 0; i-- {
			e := entries[i]
			if e.backup == "" {
				err = errors.Join(err, os.Remove(e.path))
			} else {
				err = errors.Join(err, f.replace(e.backup, e.path))
			}
		}
	}
	return err
}

func (f files) appendLog(path string, r row) error {
	b, err := encode(r, false)
	if err != nil {
		return err
	}
	info, err := f.lstat(path)
	fresh := errors.Is(err, os.ErrNotExist)
	var size int64
	if !fresh {
		if err != nil || !info.Mode().IsRegular() {
			return invalid
		}
		size = info.Size()
	}
	h, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = h.Write(b)
	if closeErr := h.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if fresh {
			return errors.Join(err, os.Remove(path))
		}
		return errors.Join(err, os.Truncate(path, size))
	}
	return nil
}
