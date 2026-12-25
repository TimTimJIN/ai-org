package autopilot

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// RelaySlack is what a relay gets beyond its own limit to stop by itself.
const RelaySlack = 15 * time.Minute

// Outcome is how a relay ended. Only Continue leaves the case free to run again.
type Outcome struct {
	Kind, Reason, Relay, Dir string
	Exit                     *int
	Notes                    []string
	Continue                 bool
}

var outcomeKind = regexp.MustCompile("^[a-z][a-z_]{0,31}$")

// ReadOutcome judges the result file of a relay that exited with code by itself.
// The relay writes the file, so nothing in it is trusted beyond its fixed forms.
func ReadOutcome(raw []byte, code int, output string) Outcome {
	o := Outcome{Kind: "crash", Reason: output, Exit: &code}
	var r struct {
		Outcome, Kind, Reason string
		Run                   string `json:"run_id"`
		Dir                   string `json:"run_dir"`
	}
	if !uniqueObject(raw) || json.Unmarshal(raw, &r) != nil {
		return o
	}
	if stepID.MatchString(r.Run) {
		o.Relay, o.Dir = r.Run, r.Dir
	}
	switch {
	case r.Outcome == "done" && r.Kind == "done" && code == 0:
		o.Kind, o.Continue = "done", true
	case r.Outcome == "stopped" && r.Kind != "done" && outcomeKind.MatchString(r.Kind):
		o.Kind, o.Continue = r.Kind, r.Kind == "time_limit"
	default:
		return o // "started" means it never reached its own end.
	}
	o.Reason = r.Reason
	return o
}

// RelayArgs reads the options of the selected case once. The caller must verify
// the selection afterwards, which proves that the same files were read here.
func RelayArgs(root *os.Root, d Decision) (func(result string) []string, error) {
	b, e := read(root, limitsFile, "{}")
	if e != nil {
		return nil, ErrBlocked
	}
	l, e := parseLimits(b)
	if e != nil {
		return nil, ErrBlocked
	}
	if b, e = read(root, scheduleFile, noSchedule); e != nil {
		return nil, ErrBlocked
	}
	all, e := schedule(b)
	if e != nil {
		return nil, ErrBlocked
	}
	for _, x := range all {
		if x.Case != d.Case {
			continue
		}
		return func(result string) []string {
			args := []string{"run", "--case", x.Case, "--project", x.Project, "--mode", "cli", "--rounds", strconv.Itoa(x.Rounds),
				"--max-reviews", strconv.Itoa(l.Reviews), "--max-minutes", strconv.Itoa(d.Minutes),
				"--turn-minutes", strconv.Itoa(min(l.Turn, d.Minutes)), "--result-file", result}
			if x.Task != nil {
				args = append(args, "--task="+*x.Task) // One argument, so a leading dash is still text.
			} else {
				args = append(args, "--next")
			}
			if d.Mode == "unattended" {
				args = append(args, "--unattended")
			}
			return args
		}, nil
	}
	return nil, ErrBlocked
}

// LockedRun names the run that holds LOCK now and tells later whether it still does.
func LockedRun(root *os.Root) (run string, owned func() error, err error) {
	raw, e := read(root, "LOCK", "")
	var l struct {
		Run string `json:"run_id"`
		PID int
	}
	if e != nil || !uniqueObject(raw) || json.Unmarshal(raw, &l) != nil || l.PID != os.Getpid() || !stepID.MatchString(l.Run) {
		return "", nil, ErrBlocked
	}
	return l.Run, func() error {
		if b, e := read(root, "LOCK", ""); e != nil || !bytes.Equal(b, raw) {
			return ErrBlocked
		}
		return nil
	}, nil
}

// PrepareResult returns the absolute path a relay may write. It must be new.
func PrepareResult(root *os.Root, run string) (string, error) {
	if root.MkdirAll("results", 0700) != nil || present(root, "results/"+run+".json") {
		return "", ErrBlocked
	}
	return filepath.Abs(filepath.Join(root.Name(), "results", run+".json"))
}

// TakeResult reads what the relay wrote, or nothing if it wrote none.
func TakeResult(root *os.Root, run string) []byte {
	b, e := read(root, "results/"+run+".json", "")
	if e != nil {
		return nil
	}
	return b
}

// DropResult removes a result whose content is in the journal.
func DropResult(root *os.Root, run string) error {
	if e := root.Remove("results/" + run + ".json"); !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return nil
}
