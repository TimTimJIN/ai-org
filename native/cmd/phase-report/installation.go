package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Only regular files in the tagged archive are covered. A generated binary
// or an extra file requires independent verification before acceptance.
func archiveMatches(root *os.Root, stream io.Reader) (int, error) {
	return matchInventory(root, stream, map[string]bool{})
}
func matchInventory(root *os.Root, stream io.Reader, seen map[string]bool) (int, error) {
	bad := errors.New("installed archive mismatch")
	tr := tar.NewReader(stream)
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
	return inspectBuild(home, "")
}

func inspectBuild(home, evidence string) (release, error) {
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
	seen := map[string]bool{}
	r.ArchiveFiles, err = matchInventory(root, pipe, seen)
	// Drain tar padding before waiting for Git.
	_, drainErr := io.Copy(io.Discard, pipe)
	if waitErr := cmd.Wait(); waitErr != nil || drainErr != nil || err != nil {
		return release{}, errors.New("cannot verify installed archive")
	}
	r.Inventory, err = inventory(root, seen, evidence, r.Installed.Base)
	return r, err
}

// Cache content is compared as opaque bytes. No extra file is executed, and a
// rebuild digest is a local comparison, not approval or proof of provenance.
type installedInventory struct {
	Binary, Cache          string
	GitMetadata            bool
	CacheFiles, OtherFiles int
	Fingerprint            string
}

func inventory(root *os.Root, seen map[string]bool, evidence, revision string) (installedInventory, error) {
	inv := installedInventory{Binary: "missing"}
	digest := sha256.New()
	cache := sha256.New()
	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// The top-level Git database is outside the distributed tree.
		if path == ".git" && d.IsDir() {
			inv.GitMetadata = true
			return fs.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		name, e := filepath.Localize(path)
		if e != nil || !d.Type().IsRegular() {
			return errors.New("unexpected installation entry")
		}
		if seen[name] {
			delete(seen, name)
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() {
			return errors.New("invalid installed file")
		}
		digest.Write([]byte(path + "\x00" + info.ModTime().UTC().String() + "\x00" + strconv.FormatInt(info.Size(), 10) + "\x00"))
		switch {
		case path == "native/ai-org.exe":
			hash, e := binaryDigest(root, name, info)
			if e != nil {
				return e
			}
			digest.Write([]byte(hash))
			inv.Binary = verifyDigest(evidence, revision, hash)
		case filepath.Base(filepath.Dir(name)) == "__pycache__" && filepath.Ext(name) == ".pyc":
			hash, e := binaryDigest(root, name, info)
			if e != nil {
				return e
			}
			digest.Write([]byte(hash))
			cache.Write([]byte(path + "\x00" + hash + "\x00"))
			inv.CacheFiles++
		default:
			inv.OtherFiles++
		}
		return nil
	})
	if err != nil || len(seen) != 0 {
		return installedInventory{}, errors.New("incomplete installation inventory")
	}
	if inv.CacheFiles > 0 {
		inv.Cache = verifyArtifact(evidence, "cache-", revision, hex.EncodeToString(cache.Sum(nil)))
	}
	inv.Fingerprint = hex.EncodeToString(digest.Sum(nil))
	return inv, nil
}

func binaryDigest(root *os.Root, name string, info fs.FileInfo) (string, error) {
	f, e := root.Open(name)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, f)
	st, err := f.Stat()
	if e != nil || err != nil || !os.SameFile(info, st) || n != info.Size() || st.Size() != n || !st.ModTime().Equal(info.ModTime()) {
		return "", errors.New("binary changed")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyDigest(dir, revision, hash string) string {
	return verifyArtifact(dir, "native-", revision, hash)
}
func verifyArtifact(dir, prefix, revision, hash string) string {
	if dir == "" || len(revision) != 40 {
		return "unverified"
	}
	if _, e := hex.DecodeString(revision); e != nil {
		return "unverified"
	}
	path := filepath.Join(dir, prefix+revision+".sha256")
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 66 {
		return "unverified"
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return "unverified"
	}
	if strings.TrimSpace(string(data)) != hash {
		return "mismatch"
	}
	return "matched"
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
