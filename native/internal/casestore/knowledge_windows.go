package casestore

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

var reservedKnowledge = regexp.MustCompile("^(con|prn|aux|nul|com[0-9]|lpt[0-9])[.]json$")

func validKnowledgeName(name string) bool {
	return knowledgeName.MatchString(name) && !reservedKnowledge.MatchString(name) && filepath.IsLocal(name)
}

var knowledgeName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,79}[.]json$")

// KnowledgeFiles reads a trusted knowledge root. Hold the directory handles
// and writer gate across validation and create-only publication. A nil
// prepare reads without creating a missing records folder or gate.
func KnowledgeFiles(path string, prepare func(map[string][]byte) (string, []byte, error)) (map[string][]byte, error) {
	root, h, e := pinRoot(path)
	if e != nil {
		return nil, e
	}
	defer syscall.CloseHandle(h)
	dir := filepath.Join(root, "records")
	if prepare != nil {
		if e = os.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, e
		}
	}
	dir, folder, e := pinRoot(dir)
	if prepare == nil && errors.Is(e, os.ErrNotExist) {
		return map[string][]byte{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer syscall.CloseHandle(folder)
	if prepare != nil {
		gate, e := (&Store{}).openFileChecked(filepath.Join(dir, ".knowledge-lock"), syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, syscall.OPEN_ALWAYS)
		if e != nil {
			return nil, e
		}
		defer syscall.CloseHandle(gate)
	}
	files, e := knowledgeSnapshot(dir)
	if e != nil || prepare == nil {
		return files, e
	}
	name, raw, e := prepare(files)
	if e != nil {
		return nil, e
	}
	if !validKnowledgeName(name) {
		return nil, ErrName
	}
	if len(raw) > MaxBytes {
		return nil, ErrTooLarge
	}
	return nil, publishJSON(dir, name, raw)
}

func knowledgeSnapshot(dir string) (map[string][]byte, error) {
	entries, e := os.ReadDir(dir)
	if e != nil {
		return nil, e
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		if !validKnowledgeName(name) {
			return nil, ErrName
		}
		b, e := (&Store{}).readFile(filepath.Join(dir, name))
		if e != nil {
			return nil, e
		}
		files[name] = b
	}
	return files, nil
}
