package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// The committed old Python code and tests that last passed tools/check.py.
//
//go:embed legacy.sha256
var legacyPin string

var errLegacy = errors.New("the old Python code changed: run python tools/check.py --require-mcp, then record the new value in native/cmd/check/legacy.sha256")

// legacyDigest names the committed content of the old code. Object names do not
// depend on line endings. Uncommitted changes there have no name and are refused.
func legacyDigest(root string) (string, error) {
	// The tests in hub also load legacy/forward.py.
	folders := []string{"--", "hub", "extensions", "tools", "legacy"}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", append(args, folders...)...)
		cmd.Dir = root
		return cmd.Output()
	}
	dirty, err := git("status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if len(dirty) != 0 {
		return "", errLegacy
	}
	tree, err := git("ls-tree", "-r", "-z", "--full-tree", "HEAD")
	if err != nil {
		return "", err
	}
	if bytes.Count(tree, []byte{0}) == 0 {
		return "", errors.New("the old Python code is not in this checkout")
	}
	sum := sha256.Sum256(tree)
	return hex.EncodeToString(sum[:]), nil
}

// legacyUnchanged replaces a run of the old Python tests. While the code and its
// tests are the ones that passed, running them again adds nothing.
func legacyUnchanged(root, pin string) error {
	got, err := legacyDigest(root)
	if err != nil {
		return err
	}
	if got != strings.TrimSpace(pin) {
		return fmt.Errorf("%w (now %s)", errLegacy, got)
	}
	return nil
}
