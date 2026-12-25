package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"
)

var releaseName = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$`)

// Only inspect a trusted local installation. Do not follow a junction to
// another release or silently resolve a relative path against the caller.
func localDir(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(filepath.VolumeName(path)) != 2 || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	for {
		name, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return false
		}
		a, err := syscall.GetFileAttributes(name)
		if err != nil || a&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 || a&syscall.FILE_ATTRIBUTE_DIRECTORY == 0 {
			return false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return true
		}
		path = parent
	}
}

func regularLocalFile(path string) bool {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	a, err := syscall.GetFileAttributes(name)
	return err == nil && a&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|syscall.FILE_ATTRIBUTE_DIRECTORY) == 0
}

func stableFile(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil || !regularLocalFile(path) || !st.Mode().IsRegular() || st.Size() > 32768 {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	cur, err := f.Stat()
	if err != nil || !os.SameFile(st, cur) {
		return nil, invalid
	}
	b, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil || len(b) > 32768 || !utf8.Valid(b) {
		return nil, invalid
	}
	return b, nil
}

type installation struct{ home, data, project string }

func stableHome(root string) (string, error) {
	loc, err := resolveInstallation(root)
	return loc.home, err
}

func resolveInstallation(root string) (installation, error) {
	if !strings.EqualFold(filepath.Base(root), "current") || !localDir(root) {
		return installation{}, invalid
	}
	config, err := stableFile(filepath.Join(root, "location.json"))
	if err != nil {
		return installation{}, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(config))
	if t, e := dec.Token(); e != nil || t != json.Delim('{') {
		return installation{}, invalid
	}
	values := map[string]string{}
	for dec.More() {
		key, e := dec.Token()
		k, ok := key.(string)
		var v string
		if e != nil || !ok || (k != "data" && k != "project") || values[k] != "" || dec.Decode(&v) != nil || !localDir(v) {
			return installation{}, invalid
		}
		values[k] = v
	}
	if t, e := dec.Token(); e != nil || t != json.Delim('}') || len(values) != 2 || dec.Decode(new(any)) != io.EOF {
		return installation{}, invalid
	}
	raw, e := stableFile(filepath.Join(values["data"], "ai-org-home.txt"))
	if e != nil {
		return installation{}, invalid
	}
	home := strings.TrimSpace(string(raw))
	tag := filepath.Base(home)
	if !releaseName.MatchString(tag) || home != filepath.Join(filepath.Dir(root), tag) || !localDir(filepath.Join(home, "native")) {
		return installation{}, invalid
	}
	exe := filepath.Join(home, "native", "ai-org.exe")
	st, e := os.Lstat(exe)
	if e != nil || !regularLocalFile(exe) || !st.Mode().IsRegular() || st.Size() == 0 {
		return installation{}, invalid
	}
	return installation{home, values["data"], values["project"]}, nil
}

func stableLookup(root string, args []string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "--home" && args[0] != "--git-dir") {
		return invalid
	}
	home, err := stableHome(root)
	if err != nil {
		return err
	}
	if args[0] == "--git-dir" {
		hooks := filepath.Join(home, "extensions", "dev", "githooks")
		if !localDir(hooks) {
			return invalid
		}
		home = filepath.ToSlash(hooks)
	}
	_, err = fmt.Fprintln(out, home)
	return err
}
