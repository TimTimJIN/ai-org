// Command phase-report is read-only. It uses local tracking refs, not a network
// lookup, and does not authorize or execute a push, switch, or rollback.
package main

import (
	"ai-org/native/extensions/autopilot"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type delta struct {
	Base          string
	Ahead, Behind int
}
type report struct {
	Scope    string
	Handoff  handoff
	Evidence map[string]audit
	AsOf     time.Time
	Revision int
	Stages   map[string][]string
	Next     autopilot.Selection
	Runs     autopilot.Metrics
	Monitor  string
	Release  release
}
type release struct {
	Inventory              installedInventory
	ArchiveFiles           int `json:",omitempty"`
	Head, InstalledTag     string
	Tracking, Installed    delta
	Push, Switch, Rollback string
}

func git(args ...string) (string, error) {
	b, e := exec.Command("git", args...).Output()
	return strings.TrimSpace(string(b)), e
}
func compare(base, head string) (delta, error) {
	s, e := git("rev-list", "--left-right", "--count", base+"..."+head)
	var d delta
	if e != nil {
		return d, e
	}
	d.Base = base
	if n, e := fmt.Sscan(s, &d.Behind, &d.Ahead); e != nil || n != 2 {
		return d, fmt.Errorf("bad counts")
	}
	return d, nil
}
func gate(d delta) string {
	switch {
	case d.Behind != 0:
		return "reconcile"
	case d.Ahead == 0:
		return "aligned"
	default:
		return "approval_required"
	}
}
func inspect(tag string) (release, error) {
	var r release
	if !regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[a-z]+\.[0-9]+)?$`).MatchString(tag) {
		return r, fmt.Errorf("unknown tag")
	}
	r.InstalledTag = tag
	var e error
	if r.Head, e = git("rev-parse", "--verify", "HEAD^{commit}"); e != nil {
		return r, e
	}
	remote, e := git("rev-parse", "--verify", "refs/remotes/origin/main^{commit}")
	if e != nil {
		return r, e
	}
	installed, e := git("rev-parse", "--verify", "refs/tags/"+tag+"^{commit}")
	if e != nil {
		return r, e
	}
	if r.Tracking, e = compare(remote, r.Head); e != nil {
		return r, e
	}
	if r.Installed, e = compare(installed, r.Head); e != nil {
		return r, e
	}
	r.Push = gate(r.Tracking)
	r.Switch = gate(r.Installed)
	r.Rollback = "separate_approval_required"
	if r.Switch == "approval_required" && r.Push != "aligned" {
		r.Switch = "pending_remote_verification"
	}
	return r, nil
}
func watch(path string, at time.Time) string {
	info, e := os.Stat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 64 {
		return "unknown"
	}
	if age := at.Sub(info.ModTime()); age < 0 || age > time.Minute {
		return "stale_or_clock_error"
	}
	b, e := os.ReadFile(path)
	if e != nil || !regexp.MustCompile("^[a-z_]{1,64}$").Match(b) {
		return "unknown"
	}
	return string(b)
}
func run(args []string) error {
	html := len(args) > 0 && args[0] == "-html"
	both := len(args) > 0 && args[0] == "-both"
	if html || both {
		args = args[1:]
	}
	if len(args) < 4 || len(args) > 6 || (html || both) && len(args) == 6 {
		return fmt.Errorf("usage: phase-report [-html|-both] PARENT_OUTPUTS OWNER REVISION WATCH_FILE [FROM_RUN [BASE_REPORT (JSON only)]]")
	}
	rev, e := strconv.Atoi(args[2])
	if e != nil {
		return e
	}
	dir, e := filepath.Abs(args[0])
	if e != nil {
		return e
	}
	b, e := autopilot.LoadBoard(filepath.Join(dir, "phase1-board"), rev)
	if e != nil {
		return e
	}
	r := report{AsOf: time.Now(), Revision: rev, Stages: map[string][]string{}}
	if r.Next, e = b.Select(args[1], r.AsOf); e != nil {
		return e
	}
	for _, w := range b.Items {
		stage := w.Stage(r.AsOf)
		r.Stages[stage] = append(r.Stages[stage], w.ID)
	}
	ledger := filepath.Join(dir, "phase1-codex-runs.jsonl")
	f, e := os.Open(ledger)
	if e != nil {
		return e
	}
	defer f.Close()
	from := ""
	if len(args) >= 5 {
		from = args[4]
		if from == "" {
			return fmt.Errorf("missing run")
		}
	}
	r.Scope = reportScope(filepath.Base(filepath.Dir(dir)), b.Owner, from)
	fingerprint := sha256.New()
	if r.Runs, e = autopilot.MeasureFrom(io.TeeReader(f, fingerprint), from); e != nil {
		return e
	}
	raw, e := os.ReadFile(filepath.Join(dir, "..", "..", "..", "ai-org-home.txt"))
	if e != nil {
		return e
	}
	if r.Release, e = inspectBuild(string(raw), filepath.Join(dir, "phase1-evidence")); e != nil {
		return e
	}

	proofDir := filepath.Join(dir, "phase1-evidence")
	var proofs []evidenceSnapshot
	r.Evidence, proofs = auditBoard(proofDir, b, r.Release, r.AsOf)
	r.Handoff, e = plan(b, args[1], r.Release.Head, r.AsOf, r.Evidence)
	if e != nil {
		return e
	}
	again, err := os.ReadFile(filepath.Join(dir, "..", "..", "..", "ai-org-home.txt"))
	if err != nil || string(again) != string(raw) {
		return fmt.Errorf("installed path changed during audit")
	}
	if latest, err := inspectBuild(string(again), filepath.Join(dir, "phase1-evidence")); err != nil || latest != r.Release {
		return fmt.Errorf("release refs changed during audit")
	}
	if !stableEvidence(proofDir, proofs, r.AsOf) {
		return fmt.Errorf("evidence changed during audit")
	}
	if e = currentSnapshot(filepath.Join(dir, "phase1-board"), b); e != nil {
		return e
	}
	if !unchanged(ledger, fingerprint.Sum(nil)) {
		return fmt.Errorf("ledger changed during audit")
	}
	r.Monitor = watch(args[3], time.Now())
	r.selectNext(b.Pending)
	if both {
		return combined(os.Stdout, r)
	}
	if html {
		return dashboard(os.Stdout, r)
	}
	if len(args) == 6 {
		var baseline report
		raw, err := os.ReadFile(args[5])
		if err != nil {
			return err
		}
		if json.Unmarshal(raw, &baseline) != nil {
			return fmt.Errorf("invalid report")
		}
		prior, err := autopilot.LoadBoard(filepath.Join(dir, "phase1-board"), baseline.Revision)
		if err != nil || prior.Owner != b.Owner {
			return fmt.Errorf("unrelated baseline")
		}
		result, err := compactFrom(raw, baseline, r)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}

// Even with no pending board entry, the ledger can contain an unfinished
// worker. Do not infer a crash, finish its run, or offer concurrent work.
func (r *report) selectNext(pending string) {
	state := ""
	switch {
	case r.Monitor == "testing":
		state = "testing"
	case r.Monitor != "healthy":
		state = "blocked"
	case r.Runs.Open != 0:
		state = "open_run"
	}
	if state != "" {
		for _, s := range r.Handoff.Steps {
			r.Handoff.Deferred[s.ID] = state
		}
		r.Handoff.Steps = nil
		r.Handoff.State = state
		r.Next = autopilot.Selection{Action: state}
		return
	}
	r.Handoff.calibrate(r.Runs)
	if len(r.Handoff.Steps) > 0 {
		s := r.Handoff.Steps[0]
		r.Next = autopilot.Selection{ID: s.ID, Action: s.Actions[0]}
		if s.EstimateMinutes != nil {
			r.Next.EstimateMinutes = *s.EstimateMinutes
		}
	} else if pending == "" {
		r.Next = autopilot.Selection{Action: r.Handoff.State}
	}
}

func unchanged(path string, initial []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	current := sha256.New()
	_, err = io.Copy(current, f)
	return err == nil && bytes.Equal(initial, current.Sum(nil))
}
