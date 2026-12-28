// Command forward is a Windows development launcher for trusted local
// data and version directories. Only explicitly listed operations are enabled.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var invalid = errors.New("invalid launcher settings or unsupported command")
var caseName = regexp.MustCompile("^case-[a-f0-9]{32}$")
var variable = regexp.MustCompile("%[A-Za-z_][A-Za-z0-9_]*%")

// commands are the names each fixed entry accepts. The selected version checks
// the arguments, so an entry never needs replacing when an option is added.
var commands = map[string][]string{
	"ai_org.exe":        {"start", "status", "guard", "pause-ack", "finish", "report"},
	"workspace_hub.exe": {"queue-draft", "draft-status", "confirm-draft", "acknowledge", "snapshot", "review-note", "recover", "work-state", "confirm-direction"},
}

var errToken = errors.New("トークンを引数に書く claim・release は使えません。ai_org.exe の start・finish を使ってください。")

func casework(name string, args []string) ([]string, error) {
	name = strings.ToLower(name)
	if len(args) == 0 {
		switch name {
		case "app.exe":
			return []string{"chat-relay"}, nil
		case "workspace_hub.exe", "hub_ui.exe":
			return []string{"desktop"}, nil
		}
		return nil, invalid
	}
	if name == "knowledge.exe" {
		return append([]string{"knowledge"}, args...), nil
	}
	if name == "workspace_hub.exe" && (args[0] == "claim" || args[0] == "release") {
		return nil, errToken
	}
	if !slices.Contains(commands[name], args[0]) {
		return nil, invalid
	}
	return args, nil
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
		if len(args) == 4 && args[0] == "tick" {
			if args[1] == "--queue" && caseName.MatchString(args[2]) && args[3] == "--dry-run" {
				return []string{"autopilot", "tick", "--queue", args[2], "--dry-run"}, nil
			}
			if args[1] == "--dry-run" && args[2] == "--queue" && caseName.MatchString(args[3]) {
				return []string{"autopilot", "tick", "--queue", args[3], "--dry-run"}, nil
			}
		}
		if len(args) == 2 && args[0] == "tick" && args[1] == "--dry-run" {
			return []string{"autopilot", "tick", "--dry-run"}, nil
		}
		if len(args) == 3 && args[0] == "controls" && args[1] == "--case" && caseName.MatchString(args[2]) {
			return []string{"autopilot", "status", args[2]}, nil
		}
		return nil, invalid
	}
	return casework(name, args)
}

func launch(self string, args []string) error {
	if strings.EqualFold(filepath.Base(self), "dev.exe") {
		if len(args) > 0 && args[0] == "finish" {
			return launchFinish(filepath.Dir(self), args[1:])
		}
		if len(args) == 1 && args[0] == "claude-guard" {
			return launchGuard(self)
		}
		if len(args) == 0 || args[0] != "register" {
			return stableLookup(filepath.Dir(self), args, os.Stdout)
		}
	}
	target, data, args, err := route(self, args)
	if err != nil {
		return err
	}
	cmd := exec.Command(target, args...)
	cmd.Env = append(os.Environ(), "AI_ORG_DATA="+data)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// route finds the selected version and what to ask of it.
func route(self string, args []string) (target, data string, argv []string, err error) {
	if !filepath.IsAbs(self) {
		return "", "", nil, invalid
	}
	if strings.EqualFold(filepath.Base(self), "dev.exe") {
		loc, err := resolveInstallation(filepath.Dir(self))
		if err != nil {
			return "", "", nil, err
		}
		return filepath.Join(loc.home, "native", "ai-org.exe"), loc.data, append([]string{"dev"}, args...), nil
	}
	if argv, err = forwarded(filepath.Base(self), args); err != nil {
		return "", "", nil, err
	}
	data = filepath.Dir(self)
	target, err = destination(data)
	return target, data, argv, err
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
		if !errors.Is(err, errToken) {
			err = invalid
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
