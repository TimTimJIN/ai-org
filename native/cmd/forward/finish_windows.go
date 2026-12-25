package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Any local checkout can finish; the selected version looks up its case. Do not
// forward unchecked flags, accept implicit tokens, or relax the native
// clean-tree and status checks.
func finishArgs(loc installation, args []string) ([]string, error) {
	var project, token string
	turn := false
	for len(args) > 0 {
		key := args[0]
		args = args[1:]
		switch {
		case key == "--turn-done" && !turn:
			turn = true
		case key == "--project" && project == "" && len(args) > 0 && localDir(args[0]):
			project, args = args[0], args[1:]
			if strings.EqualFold(project, loc.project) {
				project = loc.project
			}
		case key == "--token-file" && token == "" && len(args) > 0 && validTokenPath(args[0]):
			token, args = args[0], args[1:]
		default:
			return nil, invalid
		}
	}
	if project == "" || token == "" {
		return nil, invalid
	}
	out := []string{"dev", "finish", "--project", project, "--token-file", token}
	if turn {
		out = append(out, "--turn-done")
	}
	return out, nil
}

func validTokenPath(path string) bool {
	return localDir(filepath.Dir(path)) && filepath.Clean(path) == path &&
		!strings.ContainsAny(filepath.Base(path), ":\r\n") && regularLocalFile(path)
}

func launchFinish(root string, args []string) error {
	loc, err := resolveInstallation(root)
	if err != nil {
		return err
	}
	argv, err := finishArgs(loc, args)
	if err != nil {
		return err
	}
	child := exec.Command(filepath.Join(loc.home, "native", "ai-org.exe"), argv...)
	token := argv[5] // finishArgs emits one canonical order.
	child.Env = append(os.Environ(), "AI_ORG_DATA="+loc.data, "AI_ORG_TOKEN_FILE="+token)
	project := argv[3]
	child.Dir, child.Stdout, child.Stderr = project, os.Stdout, os.Stderr
	if err := child.Run(); err != nil {
		return err
	}
	if project != loc.project {
		return nil // Only the configured checkout deploys.
	}
	// The claim has already been returned. A pending update must never
	// turn success into a retry of finish.
	if _, err := os.Lstat(token); !os.IsNotExist(err) || afterFinish(root, loc) != nil {
		fmt.Fprintln(os.Stderr, "[ai-org] finish succeeded; release pending, inspect history.")
	}
	return nil
}

func afterFinish(root string, before installation) error {
	ready := filepath.Join(root, "ready.json")
	if _, err := os.Lstat(ready); os.IsNotExist(err) {
		return nil
	}
	loc, err := resolveInstallation(root)
	tool := filepath.Join(root, "promote.exe")
	if err != nil || loc != before || !regularLocalFile(ready) || !regularLocalFile(tool) {
		return invalid
	}
	cmd := exec.Command(tool, "routine", ready, loc.data, filepath.Dir(root))
	cmd.Dir, cmd.Stdout, cmd.Stderr = loc.project, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "AI_ORG_TOKEN_FILE=")
	return cmd.Run()
}
