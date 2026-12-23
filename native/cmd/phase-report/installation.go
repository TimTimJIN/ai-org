package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Only regular files in the tagged archive are covered. A generated binary
// or an extra file requires independent verification before acceptance.
func archiveMatches(root *os.Root, stream io.Reader) (int, error) {
	bad := errors.New("installed archive mismatch")
	tr := tar.NewReader(stream)
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, bad
		}
		switch h.Typeflag {
		case tar.TypeDir, tar.TypeXGlobalHeader:
			continue
		case tar.TypeReg:
		default:
			return 0, bad
		}
		name, err := filepath.Localize(h.Name)
		if err != nil || seen[name] {
			return 0, bad
		}
		seen[name] = true
		st, err := root.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Size() != h.Size {
			return 0, bad
		}
		f, err := root.Open(name)
		if err != nil {
			return 0, bad
		}
		equal := sameContent(f, tr, h.Size)
		if closeErr := f.Close(); closeErr != nil || !equal {
			return 0, bad
		}
	}
	if len(seen) == 0 {
		return 0, bad
	}
	return len(seen), nil
}

func inspectInstallation(home string) (release, error) {
	home = strings.TrimSpace(home)
	if !filepath.IsAbs(home) {
		return release{}, errors.New("missing absolute installation path")
	}
	r, err := inspect(filepath.Base(home))
	if err != nil {
		return release{}, err
	}
	st, err := os.Lstat(home)
	if err != nil || !st.IsDir() || st.Mode()&fs.ModeSymlink != 0 {
		return release{}, errors.New("invalid installation directory")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return release{}, err
	}
	defer root.Close()
	repo, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return release{}, err
	}
	cmd := exec.Command("git", "-C", repo, "archive", "--format=tar", r.Installed.Base)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return release{}, err
	}
	if err = cmd.Start(); err != nil {
		return release{}, err
	}
	r.ArchiveFiles, err = archiveMatches(root, pipe)
	// Drain tar padding before waiting for Git.
	_, drainErr := io.Copy(io.Discard, pipe)
	if waitErr := cmd.Wait(); waitErr != nil || drainErr != nil || err != nil {
		return release{}, errors.New("cannot verify installed archive")
	}
	return r, nil
}

func sameContent(file, expected io.Reader, size int64) bool {
	var actual, want [32768]byte
	for size > 0 {
		n := min(size, int64(len(want)))
		if _, err := io.ReadFull(expected, want[:n]); err != nil {
			return false
		}
		if _, err := io.ReadFull(file, actual[:n]); err != nil || !bytes.Equal(actual[:n], want[:n]) {
			return false
		}
		size -= n
	}
	n, err := file.Read(actual[:1])
	return n == 0 && err == io.EOF
}
