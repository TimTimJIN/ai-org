// Command promote installs a locally approved, immutable tag. It never pushes,
// resumes a scheduler, edits shared settings, or deletes old installations.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var commitRE = regexp.MustCompile("^[a-f0-9]{40}$")

// The shared instructions still start these files of the selected version.
var entryScripts = []string{"hub/ai_org.py", "extensions/autopilot/autopilot.py", "extensions/dev/dev.py"}

func command(dir, tool string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	out, e := cmd.Output()
	if e != nil {
		return "", invalid
	}
	return strings.TrimSpace(string(out)), nil
}
func git(dir string, args ...string) string {
	s, e := command(dir, "git", args...)
	if e != nil {
		return "<error>"
	}
	return s
}
func digest(path string) string {
	if !plain(path, false) {
		return ""
	}
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (r release) valid() bool {
	for _, p := range []string{r.Data, r.Base} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || !plain(p, true) {
			return false
		}
	}
	return tagRE.MatchString(r.From) && tagRE.MatchString(r.To) && r.From != r.To && commitRE.MatchString(r.Revision)
}
func (r release) check(tag string) error {
	home := filepath.Join(r.Base, tag)
	for _, path := range []string{home, filepath.Join(home, "native", "ai-org.exe")} {
		if e := inPlace(path); e != nil {
			return e
		}
	}
	rev := git("", "rev-parse", "refs/tags/"+tag+"^{commit}")
	if !commitRE.MatchString(rev) {
		return refuse("no tag " + tag + " here; run in the repository that has it")
	}
	if !plain(home, true) || git(home, "rev-parse", "HEAD") != rev || git(home, "status", "--porcelain", "--untracked-files=all") != "?? native/ai-org.exe" {
		return invalid
	}
	exe := filepath.Join(home, "native", "ai-org.exe")
	sum := digest(exe)
	if sum == "" || tag == r.From && sum != r.PriorBinary || tag == r.To && (rev != r.Revision || sum != r.Binary) {
		return invalid
	}
	for _, rel := range entryScripts {
		path := filepath.Join(home, rel)
		if !plain(path, false) {
			return invalid
		}
		if e := inPlace(path); e != nil {
			return e
		}
	}
	return starts(home, exe)
}

// starts confirms that the installed program runs. Versions before rc.13 answer
// no help in Go. Their entry points are the Python ones, which are asked instead,
// so that returning to such a version stays possible.
func starts(home, exe string) error {
	if absent(filepath.Join(home, "native", "cmd", "ai-org", "help_windows.go")) {
		for _, rel := range entryScripts {
			if _, e := command(home, "python", "-B", filepath.Join(home, rel), "--help"); e != nil {
				return invalid
			}
		}
		return nil
	}
	for _, args := range [][]string{{"--help"}, {"start", "--help"}, {"finish", "--help"}} {
		out, e := command(home, exe, args...)
		if e != nil || !strings.HasPrefix(out, "使い方: "+strings.Join(append([]string{"ai-org"}, args[:len(args)-1]...), " ")+" ") {
			return invalid
		}
	}
	return nil
}
func (r release) prepare() error {
	if len(r.Binary) != 64 || len(r.PriorBinary) != 64 || !r.reviewOK(displayState) || git("", "rev-parse", "refs/tags/"+r.To+"^{commit}") != r.Revision {
		return invalid
	}
	home := filepath.Join(r.Base, r.To)
	if _, e := os.Lstat(home); os.IsNotExist(e) {
		tmp, e := os.MkdirTemp(r.Base, ".candidate-")
		if e != nil {
			return e
		}
		if e = inPlace(tmp); e != nil {
			return errors.Join(e, os.Remove(tmp))
		}
		repo, e := os.Getwd()
		if e != nil {
			return e
		}
		if _, e = command(repo, "git", "clone", "--no-local", "--single-branch", "--branch", r.To, repo, tmp); e != nil {
			return e
		}
		if git(tmp, "rev-parse", "HEAD") != r.Revision {
			return invalid
		}
		if _, e = command(filepath.Join(tmp, "native"), "go", "build", "-trimpath", "-buildvcs=false", "-o", "ai-org.exe", "./cmd/ai-org"); e != nil {
			return e
		}
		if digest(filepath.Join(tmp, "native", "ai-org.exe")) != r.Binary {
			return invalid
		}
		if e = os.Rename(tmp, home); e != nil {
			return e
		}
	}
	return r.check(r.To)
}

type summary struct {
	Current, Proposed, BaseCommit, TargetCommit, Distance, Changes string
	Protected, Candidates                                          []string
}

func (r release) plan() (summary, error) {
	t, e := r.current()
	if e != nil {
		return summary{}, e
	}
	a := git("", "rev-parse", "refs/tags/"+t+"^{commit}")
	if !commitRE.MatchString(a) || git("", "rev-parse", "refs/tags/"+r.To+"^{commit}") != r.Revision {
		return summary{}, invalid
	}
	x := summary{Current: t, Proposed: r.To, BaseCommit: a, TargetCommit: r.Revision, Distance: git("", "rev-list", "--left-right", "--count", a+"..."+r.Revision), Changes: git("", "diff", "--shortstat", a, r.Revision)}
	if x.Distance == "<error>" || x.Changes == "<error>" {
		return summary{}, invalid
	}
	list, e := os.ReadDir(r.Base)
	if e != nil {
		return summary{}, e
	}
	for _, v := range list {
		n := v.Name()
		if !tagRE.MatchString(n) || !v.IsDir() {
			continue
		}
		if n == previous(r.Base) || n == t || n == r.To || n == r.From || slices.Contains(r.Preserve, n) || !absent(filepath.Join(r.Base, n, ".keep")) {
			x.Protected = append(x.Protected, n)
		} else {
			x.Candidates = append(x.Candidates, n)
		}
	}
	return x, nil
}
func previous(base string) string {
	b, e := os.ReadFile(filepath.Join(base, "release-previous.txt"))
	if e != nil {
		return ""
	}
	// A person may have written it with an editor.
	return strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
}
func absent(path string) bool { _, e := os.Lstat(path); return os.IsNotExist(e) }
func execute(mode string, r release) error {
	if !r.valid() {
		return refuse("the manifest needs existing absolute Data and Base, two version names and a full Revision")
	}
	if mode == "confirm-recovery" { // Before plan, so that a refusal names its reason.
		return r.confirmRecovery(r.check)
	}
	x, e := r.plan()
	if e != nil {
		return e
	}
	if mode == "plan" {
		return json.NewEncoder(os.Stdout).Encode(x)
	}
	if mode != "prepare" && mode != "apply" || x.Current != r.From {
		return invalid
	}
	return exclusive(filepath.Join(r.Base, "release.lock"), func() error {
		if blocked(r.Base) {
			return busy
		}
		if e := r.prepare(); e != nil {
			if r.record("preparation-failed", x.Changes) != nil {
				return invalid
			}
			return e
		}
		if mode == "prepare" {
			return r.record("prepared", x.Changes)
		}
		err := r.idle(func() error { return r.switchVersion(r.check, x.Changes) })
		if err != nil && !errors.Is(err, errLeftover) {
			if e := r.record("activation-failed", x.Changes); e != nil {
				return e
			}
		}
		return err
	})
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "review-display" {
		fmt.Println(displayState())
		return
	}
	if len(os.Args) >= 5 && os.Args[1] == "preview-native" {
		if e := previewNative(os.Args[2], os.Args[3], os.Args[4], os.Stdout, os.Args[5:]...); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 5 && os.Args[1] == "routine" {
		if e := routine(os.Args[2], os.Args[3], os.Args[4]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "promote plan|prepare|apply|confirm-recovery manifest.json")
		os.Exit(2)
	}
	b, e := os.ReadFile(os.Args[2])
	var r release
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e != nil || d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF {
		fmt.Fprintln(os.Stderr, "invalid release request")
		os.Exit(2)
	}
	if e = execute(os.Args[1], r); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
