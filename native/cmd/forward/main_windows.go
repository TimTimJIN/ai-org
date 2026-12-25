// Command forward is a Windows development launcher for trusted local
// data and version directories. Only explicit read-only commands are enabled.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var invalid = errors.New("invalid launcher settings or unsupported command")
var caseName = regexp.MustCompile("^case-[a-f0-9]{32}$")
var variable = regexp.MustCompile("%[A-Za-z_][A-Za-z0-9_]*%")

func allowed(name string, args []string) bool {
	if len(args) < 3 || args[1] != "--case" || !caseName.MatchString(args[2]) {
		return false
	}
	switch strings.ToLower(name) {
	case "ai_org.exe":
		return args[0] == "status" && (len(args) == 3 || len(args) == 4 && args[3] == "--json")
	case "workspace_hub.exe":
		return args[0] == "work-state" && len(args) == 3
	}
	return false
}

func destination(data string) (string, error) {
	name := filepath.Join(data, "ai-org-home.txt")
	st, err := os.Lstat(name)
	var home string
	if os.IsNotExist(err) {
		home = os.Getenv("AI_ORG_HOME")
	} else {
		if err != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
			return "", invalid
		}
		raw, err := os.ReadFile(name)
		if err != nil || !utf8.Valid(raw) {
			return "", invalid
		}
		home = strings.TrimPrefix(string(raw), "\ufeff")
	}
	home = strings.TrimSpace(home)
	missing := false
	home = variable.ReplaceAllStringFunc(home, func(v string) string {
		value := os.Getenv(v[1 : len(v)-1])
		if value == "" {
			missing = true
		}
		return value
	})
	if missing || home == "" || strings.ContainsAny(home, "\x00\r\n%") {
		return "", invalid
	}
	home = filepath.FromSlash(home)
	if strings.HasPrefix(home, "\\") {
		return "", invalid
	}
	if !filepath.IsAbs(home) {
		if filepath.VolumeName(home) != "" {
			return "", invalid
		}
		home = filepath.Join(data, home)
	}
	target := filepath.Join(home, "native", "ai-org.exe")
	st, err = os.Lstat(target)
	if err != nil || !st.Mode().IsRegular() {
		return "", invalid
	}
	return target, nil
}

// The local control flags are a subset of the Python status report.
// Never dispatch an unqualified tick or accept arbitrary native arguments.
func forwarded(name string, args []string) ([]string, error) {
	if strings.EqualFold(name, "autopilot.exe") {
		if len(args) == 2 && args[0] == "tick" && args[1] == "--dry-run" {
			return []string{"autopilot", "tick", "--dry-run"}, nil
		}
		if len(args) == 3 && args[0] == "controls" && args[1] == "--case" && caseName.MatchString(args[2]) {
			return []string{"autopilot", "status", args[2]}, nil
		}
	} else if allowed(name, args) {
		return args, nil
	}
	return nil, invalid
}

func launch(self string, args []string) error {
	if strings.EqualFold(filepath.Base(self), "dev.exe") {
		if len(args) == 1 && args[0] == "claude-guard" {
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
		return stableLookup(filepath.Dir(self), args, os.Stdout)
	}
	args, err := forwarded(filepath.Base(self), args)
	if !filepath.IsAbs(self) || err != nil {
		return invalid
	}
	data := filepath.Dir(self)
	target, err := destination(data)
	if err != nil {
		return err
	}
	cmd := exec.Command(target, args...)
	cmd.Env = append(os.Environ(), "AI_ORG_DATA="+data)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func main() {
	self, err := os.Executable()
	if err == nil {
		err = launch(self, os.Args[1:])
	}
	if err != nil {
		// A hook must also block on lookup, launch and argument errors.
		if len(os.Args) > 1 && os.Args[1] == "claude-guard" {
			fmt.Fprintln(os.Stderr, "[ai-org] edit check denied or unavailable")
			os.Exit(2)
		}
		var child *exec.ExitError
		if errors.As(err, &child) {
			os.Exit(child.ExitCode())
		}
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
