package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var routeTools = []string{"ai-org", "phase-next", "phase-report", "runstats", "watch-report", "sync-plan", "codex-watch", "complexity", "forward"}

type routeFile struct {
	name string
	size int64
	sum  [32]byte
}

// This rehearsal consumes only our own build, never an external zip.
// Retain the expected file list separately from the bytes being transported.
func assembleRoutes(dir string) ([]byte, []routeFile) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	var expected []routeFile
	for _, tool := range routeTools {
		name := tool + ".exe"
		data := read(filepath.Join(dir, name))
		entry, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			panic(err)
		}
		if _, err = entry.Write(data); err != nil {
			panic(err)
		}
		expected = append(expected, routeFile{name, int64(len(data)), sha256.Sum256(data)})
	}
	if err := z.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes(), expected
}

func unpackRoutes(raw []byte, expected []routeFile, dest string) error {
	bad := errors.New("invalid route package")
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) != len(routeTools) || len(expected) != len(routeTools) {
		return bad
	}
	// Create a new version directory. Never reuse an existing installation.
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for i, file := range z.File {
		want := expected[i]
		if want.name != routeTools[i]+".exe" || file.Name != want.name || file.Method != zip.Store || !file.Mode().IsRegular() || want.size <= 0 || file.UncompressedSize64 != uint64(want.size) {
			return bad
		}
		in, err := file.Open()
		if err != nil {
			return bad
		}
		data, err := io.ReadAll(io.LimitReader(in, want.size+1))
		if closeErr := in.Close(); closeErr != nil || err != nil || int64(len(data)) != want.size || sha256.Sum256(data) != want.sum {
			return bad
		}
		out, err := root.OpenFile(want.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			return err
		}
		_, err = out.Write(data)
		if closeErr := out.Close(); err != nil || closeErr != nil {
			return bad
		}
		saved, err := root.ReadFile(want.name)
		if err != nil || sha256.Sum256(saved) != want.sum {
			return bad
		}
	}
	return nil
}

func verifyWatchGUI(path string) error {
	f, err := pe.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		if h.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
			return nil
		}
	case *pe.OptionalHeader32:
		if h.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
			return nil
		}
	}
	return errors.New("watcher must use the Windows GUI subsystem")
}

func offlineRoutes(parent string) string {
	build := filepath.Join(parent, "build")
	if err := os.Mkdir(build, 0700); err != nil {
		panic(err)
	}
	args := []string{"build", "-trimpath", "-o", build}
	for _, name := range routeTools {
		if name == "codex-watch" {
			continue
		}
		args = append(args, "./cmd/"+name)
	}
	run("", "", 0, "go", args...)
	watch := filepath.Join(build, "codex-watch.exe")
	run("", "", 0, "go", "build", "-trimpath", "-ldflags=-H=windowsgui", "-o", watch, "./cmd/codex-watch")
	if err := verifyWatchGUI(watch); err != nil {
		panic(err)
	}
	raw, expected := assembleRoutes(build)
	version := filepath.Join(parent, "配布 v1")
	if err := os.Mkdir(version, 0700); err != nil {
		panic(err)
	}
	dest := filepath.Join(version, "native")
	if err := unpackRoutes(raw, expected, dest); err != nil {
		panic(err)
	}
	fmt.Println("Offline route files verified", len(expected))
	return dest
}
