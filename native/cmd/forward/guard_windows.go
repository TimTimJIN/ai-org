package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"unicode/utf8"
)

// Keep the hook launch separate for the standalone launch inventory.
// The child receives a validated event and fixed arguments only.
func launchGuard(self string) error {
	home, err := stableHome(filepath.Dir(self))
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(home, "native", "ai-org.exe"), "dev", "claude-guard")
	// Older guards may interpret JSON null as an empty event.
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, limit+1))
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || !json.Valid(raw) || bytes.TrimSpace(raw)[0] != '{' {
		return invalid
	}
	cmd.Stdin, cmd.Stderr = bytes.NewReader(raw), os.Stderr
	return cmd.Run()
}
