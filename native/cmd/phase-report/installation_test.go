package main

import (
	"archive/tar"
	"bytes"
	"os"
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
