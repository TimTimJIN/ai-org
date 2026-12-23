// Command forward is a Windows development launcher for trusted local
// data and version directories. Only two read-only entry points are enabled.
package main

import (
	"errors"
	"fmt"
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

func launch(self string, args []string) error {
	if !filepath.IsAbs(self) || !allowed(filepath.Base(self), args) {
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
		var child *exec.ExitError
		if errors.As(err, &child) {
			os.Exit(child.ExitCode())
		}
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
