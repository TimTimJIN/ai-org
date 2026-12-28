package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ai-org/native/extensions/dev"
)

// A local attestation for a specific tested revision, never a global switch.
type evidence struct {
	AuthorizedTag                          string
	Release                                release
	Tested, ClaudeReviewed, GeminiReviewed string
	OpenMajor                              *int
	RoutineOnly                            bool
}

func (a evidence) ready(data, base string) bool {
	r := a.Release
	return a.AuthorizedTag == r.To && r.valid() && r.Data == data && r.Base == base && a.RoutineOnly && a.OpenMajor != nil && *a.OpenMajor == 0 && r.reviewOK(displayState) && a.Tested == r.Revision && a.ClaudeReviewed == r.Revision && ((r.Gemini && a.GeminiReviewed == r.Revision) || (!r.Gemini && a.GeminiReviewed == ""))
}

// Keep the automatic lane narrow. Unknown paths require individual approval.
func ordinary(paths string) bool {
	if !strings.HasSuffix(paths, "\x00") {
		return false
	}
	for _, p := range strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00") {
		if p == "STATUS.md" || p == "README.md" || p == "native/README.md" {
			continue
		}
		if strings.ContainsAny(p, "\\:\r\n") || strings.Contains(p, "..") {
			return false
		}
		if strings.HasPrefix(p, "docs/") && strings.HasSuffix(p, ".md") {
			continue
		}
		if strings.HasPrefix(p, "native/cmd/phase-report/") || strings.HasPrefix(p, "native/cmd/runstats/") || strings.HasPrefix(p, "native/cmd/watch-report/") || strings.HasPrefix(p, "native/cmd/complexity/") || strings.HasPrefix(p, "native/cmd/impact/") {
			if strings.HasSuffix(p, ".go") {
				continue
			}
		}
		return false
	}
	return true
}
func (r release) routineDiff() bool {
	prior := git("", "rev-parse", "refs/tags/"+r.From+"^{commit}")
	if !commitRE.MatchString(prior) || prior == r.Revision || git("", "rev-parse", "HEAD") != r.Revision || git("", "rev-parse", "refs/heads/main") != r.Revision || git("", "merge-base", prior, r.Revision) != prior {
		return false
	}
	paths, e := exec.Command("git", "diff", "--no-renames", "--name-only", "-z", prior, r.Revision, "--").Output()
	return e == nil && ordinary(string(paths))
}

// fullCheck is the full verification. It is the same command as "check" in
// .ai-org.json, which finish runs.
var fullCheck = []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "native/verify.ps1"}

func verifyCandidate(home string) error {
	if dev.RunCheck(home, fullCheck, os.Stderr, 30*time.Minute) != nil {
		return invalid
	}
	return nil
}
func routine(file, data, base string) error {
	b, e := os.ReadFile(file)
	if e != nil || !plain(file, false) {
		return invalid
	}
	var a evidence
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF || !a.ready(data, base) {
		return invalid
	}
	r := a.Release
	if !r.routineDiff() {
		return invalid
	}
	return exclusive(filepath.Join(base, "routine.lock"), func() error {
		x, e := r.plan()
		if e != nil || x.Current != r.From || !absent(filepath.Join(base, "release-pending.json")) {
			return busy
		}
		if e = r.prepare(); e != nil {
			r.record("routine-preparation-failed", x.Changes)
			return e
		}
		if verifyCandidate(filepath.Join(base, r.To)) != nil {
			r.record("routine-tests-failed", x.Changes)
			return invalid
		}
		e = exclusive(filepath.Join(base, "release.lock"), func() error {
			if !absent(filepath.Join(base, "release-pending.json")) {
				return busy
			}
			return r.idle(func() error {
				now, e := os.ReadFile(file)
				if e != nil || !bytes.Equal(b, now) || !r.routineDiff() {
					return invalid
				}
				return r.switchVersion(r.check, x.Changes)
			})
		})
		if e != nil {
			r.record("routine-deferred", x.Changes)
			return e
		}
		now, e := os.ReadFile(file)
		if e != nil || !bytes.Equal(b, now) {
			return invalid
		}
		return os.Rename(file, file+"."+r.Revision+".applied")
	})
}
