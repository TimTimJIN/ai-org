package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledArchive(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("file", []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	sample := func(names ...string) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, name := range names {
			h := &tar.Header{Name: name, Mode: 0600, Size: 3}
			if err := tw.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte("abc")); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	ok := sample("file")
	if n, err := archiveMatches(root, bytes.NewReader(ok)); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	for _, bad := range [][]byte{sample(), sample("missing"), sample("file", "file"), sample("../file"), ok[:513]} {
		if _, err := archiveMatches(root, bytes.NewReader(bad)); err == nil {
			t.Fatal("accepted invalid archive")
		}
	}
	for _, changed := range []string{"abd", "abcd"} {
		if err := root.WriteFile("file", []byte(changed), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := archiveMatches(root, bytes.NewReader(ok)); err == nil {
			t.Fatal("changed installation")
		}
	}
	if _, err := inspectInstallation("v1.0.1"); err == nil {
		t.Fatal("relative installation")
	}
}

func TestContentBoundaries(t *testing.T) {
	for _, size := range []int{0, 1, 32767, 32768, 32769, 65537} {
		data := bytes.Repeat([]byte{'a'}, size)
		check := func(actual, expected []byte, want bool) {
			t.Helper()
			if sameContent(bytes.NewReader(actual), bytes.NewReader(expected), int64(size)) != want {
				t.Fatal(size)
			}
		}
		check(data, data, true)
		check(append(data, 'b'), data, false)
		if size > 0 {
			check(data[:size-1], data, false)
			check(data, data[:size-1], false)
			changed := bytes.Clone(data)
			changed[size-1] = 'b'
			check(changed, data, false)
		}
	}
}

func TestAdditionalFiles(t *testing.T) {
	r, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	evidence := t.TempDir()
	rev := strings.Repeat("b", 40)
	check := func(binary string, cache, other int) installedInventory {
		t.Helper()
		inv, e := inventory(r, map[string]bool{}, evidence, rev)
		if e != nil || inv.Binary != binary || inv.OtherFiles != other || inv.CacheFiles != cache {
			t.Fatal(inv, e)
		}
		a := verifyDelivery(audit{Stage: "accepted"}, "change", release{Inventory: inv, Tracking: delta{Base: "x"}, Installed: delta{Base: "x"}}, func(string, string) bool { return true })
		if (a.Stage == "accepted") != (binary == "matched" && other == 0 && (cache == 0 || inv.Cache == "matched")) {
			t.Fatal(a)
		}
		return inv
	}
	check("missing", 0, 0)
	if err = r.MkdirAll("native/__pycache__", 0700); err != nil {
		t.Fatal(err)
	}
	put := func(file string) {
		if e := r.WriteFile(file, []byte("abc"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	put("native/ai-org.exe")
	check("unverified", 0, 0)
	record := filepath.Join(evidence, "native-"+rev+".sha256")
	for _, body := range []string{"bad", "abc"} {
		if err = os.WriteFile(record, []byte(fmt.Sprintf("%x\r\n", sha256.Sum256([]byte(body)))), 0600); err != nil {
			t.Fatal(err)
		}
		if body == "bad" {
			check("mismatch", 0, 0)
		}
	}
	if err = r.Mkdir(".git", 0700); err != nil {
		t.Fatal(err)
	}
	put(".git/sample")
	before := check("matched", 0, 0)
	if !before.GitMetadata {
		t.Fatal("git metadata not identified")
	}
	if err = r.Mkdir("native/.git", 0700); err != nil {
		t.Fatal(err)
	}
	put("native/__pycache__/sample.pyc")
	if before.Fingerprint == check("matched", 1, 0).Fingerprint {
		t.Fatal("cache not counted")
	}
	if check("matched", 1, 0).Cache != "unverified" {
		t.Fatal("missing cache receipt")
	}
	name := "native/__pycache__/sample.pyc"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))
	receipt := fmt.Sprintf("%x", sha256.Sum256([]byte(name+"\x00"+hash+"\x00")))
	if err = os.WriteFile(filepath.Join(evidence, "cache-"+rev+".sha256"), []byte(receipt), 0600); err != nil {
		t.Fatal(err)
	}
	if check("matched", 1, 0).Cache != "matched" {
		t.Fatal("cache mismatch")
	}
	if err = r.WriteFile(name, []byte("xyz"), 0600); err != nil {
		t.Fatal(err)
	}
	if check("matched", 1, 0).Cache != "mismatch" {
		t.Fatal("changed cache accepted")
	}
	put("native/__pycache__/other.py")
	check("matched", 1, 1)
	put("native/.git/other")
	check("matched", 1, 2)
	if _, e := inventory(r, map[string]bool{"gone": true}, evidence, rev); e == nil {
		t.Fatal("lost archive file")
	}
}
