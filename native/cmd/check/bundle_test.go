package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWatchRejectsNonGUI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.exe")
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if verifyWatchGUI(path) == nil {
		t.Fatal("accepted malformed executable")
	}
	if runtime.GOOS == "windows" {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		if verifyWatchGUI(self) == nil {
			t.Fatal("accepted console test binary")
		}
	}
}

func TestRouteBundle(t *testing.T) {
	build := t.TempDir()
	for _, name := range routeTools {
		if err := os.WriteFile(filepath.Join(build, name+".exe"), []byte("sample "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw, want := assembleRoutes(build)
	dest := filepath.Join(t.TempDir(), "version one")
	if err := unpackRoutes(raw, want, dest); err != nil {
		t.Fatal(err)
	}
	if err := unpackRoutes(raw, want, dest); err == nil {
		t.Fatal("overwrote version")
	}
	for _, name := range routeTools {
		if !bytes.Equal(read(filepath.Join(build, name+".exe")), read(filepath.Join(dest, name+".exe"))) {
			t.Fatal(name)
		}
	}
	altered := append([]routeFile(nil), want...)
	altered[len(altered)-1].sum[0] ^= 1
	for _, tc := range []struct {
		name     string
		data     []byte
		expected []routeFile
	}{
		{"truncated", raw[:len(raw)/2], want},
		{"wrong build", raw, altered},
		{"incomplete", raw, want[:len(want)-1]},
		{"renamed", bytes.ReplaceAll(raw, []byte("ai-org.exe"), []byte("ai-arg.exe")), want},
		{"modified", bytes.Replace(raw, []byte("sample ai-org"), []byte("sample ai-arg"), 1), want},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := unpackRoutes(tc.data, tc.expected, filepath.Join(t.TempDir(), "v2")); err == nil {
				t.Fatal("accepted")
			}
			if string(read(filepath.Join(dest, "ai-org.exe"))) != "sample ai-org" {
				t.Fatal("old version changed")
			}
		})
	}
}
