package main

import (
	"ai-org/native/extensions/autopilot"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// No scheduler or relay is started. Use the same release gate as tick and
// publish the prediction only after the selected installation is rechecked.
func previewNative(data, base, want string, out io.Writer, options ...string) error {
	args := []string{"autopilot", "tick", "--dry-run"}
	validate := autopilot.ValidPreview
	if len(options) != 0 {
		if len(options) != 2 || options[0] != "--queue" {
			return invalid
		}
		args = append(args, options...)
		id, dry, ok := autopilot.ParseQueueTick(args[1:])
		if !ok || !dry {
			return invalid
		}
		validate = func(raw []byte) bool { return autopilot.ValidQueuePreview(raw, id) }
	}
	for _, dir := range []string{base, data} {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.TrimSpace(dir) != dir || len(filepath.VolumeName(dir)) != 2 {
			return invalid
		}
		for {
			if !plain(dir, true) {
				return invalid
			}
			if filepath.Dir(dir) == dir {
				break
			}
			dir = filepath.Dir(dir)
		}
	}
	if len(want) != 64 {
		return invalid
	}
	r := release{Base: base, Data: data}
	var response previewOutput
	err := exclusive(filepath.Join(base, "release.lock"), func() error {
		pending := filepath.Join(base, "release-pending.json")
		if !absent(pending) {
			return busy
		}
		tag, err := r.current()
		if err != nil {
			return err
		}
		home := filepath.Join(base, tag)
		bin := filepath.Join(home, "native")
		exe := filepath.Join(bin, "ai-org.exe")
		if !plain(bin, true) || !plain(exe, false) {
			return invalid
		}
		// Do not allow another process to rewrite the image while checking it.
		name, err := syscall.UTF16PtrFromString(exe)
		if err != nil {
			return invalid
		}
		h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return invalid
		}
		f := os.NewFile(uintptr(h), exe)
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return invalid
		}
		hash := sha256.New()
		if _, err = io.Copy(hash, f); err != nil || hex.EncodeToString(hash.Sum(nil)) != want {
			return invalid
		}
		unchanged := func() bool {
			selected, e := r.current()
			now, statErr := os.Lstat(exe)
			return e == nil && selected == tag && absent(pending) && plain(bin, true) && statErr == nil && os.SameFile(st, now)
		}
		if !unchanged() {
			return busy
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = home
		cmd.Env = append(os.Environ(), "AI_ORG_DATA="+data, "AI_ORG_TOKEN_FILE=")
		cmd.Stdout = &response
		if cmd.Run() != nil || !validate(response.raw) {
			return invalid
		}
		if !unchanged() {
			return busy
		}
		return nil
	})
	if err != nil {
		return err
	}
	_, err = out.Write(response.raw)
	return err
}

// Bound memory while the child writes, even for a well-formed prefix.
type previewOutput struct{ raw []byte }

func (p *previewOutput) Write(b []byte) (int, error) {
	if len(b) > autopilot.MaxPreviewBytes-len(p.raw) {
		return 0, io.ErrShortWrite
	}
	p.raw = append(p.raw, b...)
	return len(b), nil
}
