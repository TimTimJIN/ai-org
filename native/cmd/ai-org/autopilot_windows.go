package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/dev"
	"ai-org/native/internal/allocate"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func autopilotCommand(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	rest := args[1:]
	switch args[0] {
	case "stop", "resume", "release-hold":
		return controlCommand(args, out)
	case "limits":
		return limitsCommand(rest, out)
	case "usage":
		return usageCommand(rest, out)
	case "claude-token":
		return claudeTokenCommand(rest, os.Stdin, out)
	case "task-command":
		return taskCommand(rest, out)
	case "schedule":
		return scheduleCommand(rest, out)
	case "tick":
		return tickCommand(args, out)
	case "queue-end":
		if len(rest) == 2 {
			return endQueueCommand(args, out)
		}
	case "doctor":
		if len(rest) == 0 || len(rest) == 1 && rest[0] == "--live" {
			return doctorQueueCommand(args, out)
		}
	default:
		if v, ok := queueCommands[args[0]]; ok && slices.Contains(v.counts, len(rest)) {
			return withQueue(args, out, v.action)
		}
	}
	return errUsage
}

var errUsage = errors.New("autopilot tick --dry-run only")

// queueCommands read or reserve one queue. counts are the accepted numbers of
// arguments.
var queueCommands = map[string]struct {
	action queueAction
	counts []int
}{
	"queue-pending": {reserveQueueCommand, []int{3}},
	"queue-verify":  {reserveQueueCommand, []int{3}},
	"queue-begin":   {reserveQueueCommand, []int{3}},
	"queue-confirm": {completeQueueCommand, []int{7}},
	"queue-save":    {completeQueueCommand, []int{7}},
	"status":        {statusQueueCommand, []int{1}},
	"queue-plan":    {inspectQueueCommand, []int{1, 2}},
	"queue-health":  {inspectQueueCommand, []int{1}},
}

// tickCommand previews a run, or performs one with --log.
func tickCommand(args []string, out io.Writer) error {
	if len(args) == 4 {
		id, preview, ok := autopilot.ParseQueueTick(args)
		if !ok || !preview {
			return autopilot.ErrBlocked
		}
		return withQueue(args, out, func(root *os.Root, cases string, _ []string, out io.Writer) error {
			d, err := previewQueue(root, cases, id, time.Now)
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(d)
		})
	}
	if len(args) == 2 && args[1] == "--log" {
		return tickLog()
	}
	if len(args) != 2 || args[1] != "--dry-run" {
		return errUsage
	}
	return withQueue(args, out, dryRunQueueCommand)
}

// controlCommand holds the operator's switches. A run started by the scheduler
// may stop everything, but it can never lift a stop or a hold.
func controlCommand(args []string, out io.Writer) error {
	id, note := "", ""
	switch {
	case args[0] != "release-hold" && len(args) == 1:
	case args[0] == "release-hold" && len(args) == 3 && args[1] == "--case":
		id = args[2]
	case args[0] == "release-hold" && len(args) == 5 && args[1] == "--case" && args[3] == "--note":
		id, note = args[2], args[4]
	default:
		return errors.New("autopilot stop | resume | release-hold --case ID [--note TEXT]")
	}
	if args[0] != "stop" && os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
		return errors.New("自動運転の実行の中からは、保留の解除・再開はできません（利用者が行います）。")
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	dir := filepath.Join(filepath.Dir(cases), "autopilot")
	if args[0] == "stop" {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	folders, err := os.OpenRoot(cases)
	if err != nil && args[0] != "stop" { // A stop must work regardless.
		return err
	}
	if folders != nil {
		defer folders.Close()
	}
	var result map[string]any
	switch args[0] {
	case "stop":
		placed, e := autopilot.Stop(root, folders, time.Now)
		if e != nil {
			return e
		}
		result = map[string]any{"stopped": true, "relay_stops": append([]string{}, placed...)}
	case "resume":
		placed, e := autopilot.Resume(root, folders)
		if e != nil {
			return e
		}
		result = map[string]any{"resumed": true, "relay_stops_cleared": append([]string{}, placed...)}
	default:
		if err = autopilot.ReleaseHold(root, folders, id, note, time.Now); err != nil {
			return err
		}
		result = map[string]any{"released": id}
	}
	return json.NewEncoder(out).Encode(result)
}

// settingsRoot opens the scheduler folder. The root is nil if there is none yet
// and create is false, so that only looking at the settings writes nothing.
func settingsRoot(create bool) (*os.Root, error) {
	cases, err := dataRoot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(filepath.Dir(cases), "autopilot")
	if create {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return root, err
}

// limitsCommand shows or changes when and how much the scheduler may run.
// A run started by the scheduler can never widen its own limits.
func limitsCommand(args []string, out io.Writer) error {
	usage := errors.New("autopilot limits show | set [--window HH:MM-HH:MM:watch|unattended]... [--run-minutes N] ほか各上限")
	if len(args) == 0 || args[0] != "show" && args[0] != "set" || args[0] == "show" && len(args) != 1 {
		return usage
	}
	changes := map[string]int{}
	var windows [][3]string
	if args[0] == "set" {
		if os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
			return errors.New("自動運転の実行の中からは、上限を変えられません（利用者が行います）。")
		}
		set := flag.NewFlagSet("limits", flag.ContinueOnError)
		set.SetOutput(io.Discard)
		for _, key := range []string{"max_runs_per_day", "max_minutes_per_day", "max_runs_per_case_per_day", "run_minutes", "turn_minutes", "max_reviews", "max_parallel"} {
			set.Func(strings.ReplaceAll(key, "_", "-"), "", func(v string) (err error) {
				changes[key], err = strconv.Atoi(v)
				return
			})
		}
		set.Func("window", "", func(v string) error {
			// HH:MM-HH:MM:mode has fixed positions. The values are checked later.
			if len(v) < 13 || v[5] != '-' || v[11] != ':' {
				return usage
			}
			windows = append(windows, [3]string{v[:5], v[6:11], v[12:]})
			return nil
		})
		if set.Parse(args[1:]) != nil || set.NArg() != 0 || len(changes) == 0 && windows == nil {
			return usage
		}
	}
	root, err := settingsRoot(args[0] == "set")
	if err != nil {
		return err
	}
	var data []byte
	if root != nil {
		defer root.Close()
	}
	if args[0] == "show" {
		data, err = autopilot.ShowLimits(root)
	} else {
		data, err = autopilot.SetLimits(root, changes, windows)
	}
	if err != nil {
		return err
	}
	_, err = out.Write(append(data, '\n'))
	return err
}

// usageCommand records the usage that someone read from the display of an AI.
func usageCommand(args []string, out io.Writer) error {
	usage := errors.New("autopilot usage set --agent codex|claude-code --window NAME --used 0-100 --resets-at RFC3339")
	if len(args) == 0 || args[0] != "set" {
		return usage
	}
	set := flag.NewFlagSet("usage", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	var u allocate.Usage
	set.StringVar(&u.Agent, "agent", "", "")
	set.StringVar(&u.Window, "window", "", "")
	set.IntVar(&u.UsedPercent, "used", -1, "")
	resets := set.String("resets-at", "", "")
	if set.Parse(args[1:]) != nil || set.NArg() != 0 {
		return usage
	}
	var err error
	if u.ResetsAt, err = time.Parse(time.RFC3339, *resets); err != nil {
		return usage
	}
	if os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
		return errors.New("自動運転の実行の中からは、利用枠の記録を変えられません。")
	}
	root, err := settingsRoot(true)
	if err != nil {
		return err
	}
	defer root.Close()
	u.ReadAt = time.Now()
	data, err := setUsage(root, u)
	if err != nil {
		return err
	}
	_, err = out.Write(append(data, '\n'))
	return err
}

// scheduleCommand lists or changes which cases the scheduler may run.
// A run started by the scheduler can never schedule more work.
func scheduleCommand(args []string, out io.Writer) error {
	usage := errors.New("autopilot schedule list | add --case ID --project PATH [--task TEXT] [--mode auto|watch|unattended] [--rounds 1-5] | remove --case ID")
	if len(args) == 0 || args[0] != "list" && args[0] != "add" && args[0] != "remove" {
		return usage
	}
	set := flag.NewFlagSet("schedule", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	var id, project, task, mode string
	var rounds int
	if args[0] != "list" {
		set.StringVar(&id, "case", "", "")
	}
	if args[0] == "add" {
		set.StringVar(&project, "project", "", "")
		set.StringVar(&task, "task", "", "")
		set.StringVar(&mode, "mode", "auto", "")
		set.IntVar(&rounds, "rounds", 1, "")
	}
	if set.Parse(args[1:]) != nil || set.NArg() != 0 || args[0] != "list" && id == "" || args[0] == "add" && project == "" {
		return usage
	}
	if args[0] != "list" && os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
		return errors.New("自動運転の実行の中からは、予定を変えられません（利用者が行います）。")
	}
	if args[0] == "add" {
		cases, err := dataRoot()
		if err != nil {
			return err
		}
		store, err := casestore.Open(cases, id) // The case must exist.
		if err != nil {
			return err
		}
		store.Close()
		if project, err = filepath.Abs(project); err != nil {
			return err
		}
		if project, err = filepath.EvalSymlinks(project); err != nil {
			return err
		}
		if st, err := os.Stat(project); err != nil || !st.IsDir() {
			return errors.New("作業フォルダーがありません：" + project)
		}
	}
	root, err := settingsRoot(args[0] == "add")
	if err != nil {
		return err
	}
	if root != nil {
		defer root.Close()
	}
	var result any
	switch args[0] {
	case "list":
		result, err = autopilot.ShowSchedule(root)
	case "add":
		result, err = autopilot.AddSchedule(root, id, project, task, mode, rounds)
	default:
		result = map[string]string{"removed": id}
		err = autopilot.RemoveSchedule(root, id)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

func endQueueCommand(args []string, out io.Writer) error {
	cases, e := dataRoot()
	if e != nil {
		return e
	}
	folders, e := os.OpenRoot(cases)
	if e != nil {
		return autopilot.ErrBlocked
	}
	defer folders.Close()
	root, e := os.OpenRoot(filepath.Join(filepath.Dir(cases), "autopilot"))
	if e != nil {
		return autopilot.ErrBlocked
	}
	defer root.Close()
	data, e := io.ReadAll(io.LimitReader(os.Stdin, (1<<20)+1))
	if e != nil || len(data) > 1<<20 || autopilot.EndPending(root, folders, args[1], args[2], os.Getppid(), data) != nil {
		return autopilot.ErrBlocked
	}
	return json.NewEncoder(out).Encode(true)
}

func doctorQueueCommand(args []string, out io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := autopilot.Doctor(ctx, len(args) == 2)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(out).Encode(report); err != nil {
		return err
	}
	for _, d := range report {
		if !d.Installed || d.Read != nil && !*d.Read {
			return errors.New("diagnostic failed")
		}
	}
	return nil
}

type queueAction func(*os.Root, string, []string, io.Writer) error

func withQueue(args []string, out io.Writer, action queueAction) error {
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Join(filepath.Dir(cases), "autopilot"))
	if err != nil {
		return err
	}
	defer root.Close()
	return action(root, cases, args, out)
}

func reserveQueueCommand(root *os.Root, cases string, args []string, out io.Writer) error {
	var err error
	var preview struct {
		autopilot.Plan
		Git string
	}
	if json.Unmarshal([]byte(args[3]), &preview) != nil || preview.Git == "" {
		return autopilot.ErrBlocked
	}
	operation := autopilot.SavePending
	if args[0] == "queue-verify" {
		operation = autopilot.VerifyPending
	}
	available := func(dir string) bool {
		if !dev.MatchesCase(dir, args[1], filepath.Dir(cases)) {
			return false
		}
		git, e := dev.ReadLaunchState(dir)
		return e == nil && git.Fingerprint() == preview.Git && caseAvailable(cases, args[1])
	}
	var pos autopilot.Position
	if args[0] == "queue-begin" {
		folders, e := os.OpenRoot(cases)
		if e != nil {
			return autopilot.ErrBlocked
		}
		defer folders.Close()
		pos, err = autopilot.BeginPending(root, folders, args[1], args[2], os.Getppid(), preview.Plan, time.Now, available)
	} else {
		pos, err = operation(root, args[1], args[2], os.Getppid(), preview.Plan, time.Now, available)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(pos)
}

func completeQueueCommand(root *os.Root, cases string, args []string, out io.Writer) error {
	index, err := strconv.Atoi(args[6])
	if err != nil {
		return autopilot.ErrBlocked
	}
	exit, err := strconv.Atoi(args[7])
	if err != nil {
		return autopilot.ErrBlocked
	}
	c := autopilot.Completion{Case: args[1], Run: args[2], Relay: args[3], Step: args[4], Digest: args[5], Index: index, Exit: &exit}
	available := func() bool { return caseAvailable(cases, c.Case) }
	var position autopilot.Position
	if args[0] == "queue-save" {
		folders, e := os.OpenRoot(cases)
		if e != nil {
			return autopilot.ErrBlocked
		}
		defer folders.Close()
		position, err = autopilot.SaveCompletion(root, folders, c, os.Getppid(), available)
	} else {
		position, err = autopilot.CompletedCursor(root, c)
		if err == nil && !available() {
			return autopilot.ErrBlocked
		}
	}
	if err != nil {
		return autopilot.ErrBlocked
	}
	return json.NewEncoder(out).Encode(position)
}

func statusQueueCommand(root *os.Root, cases string, args []string, out io.Writer) error {
	c, err := autopilot.ObserveControls(root, args[1])
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		autopilot.Controls
		Unavailable bool `json:"case_unavailable"`
	}{c, !caseAvailable(cases, args[1])})
}

func inspectQueueCommand(root *os.Root, cases string, args []string, out io.Writer) error {
	if args[0] == "queue-health" {
		return json.NewEncoder(out).Encode(autopilot.Health(root, args[1], time.Now()))
	}
	id, owner := args[1], ""
	if len(args) == 3 {
		owner = args[2]
	}
	plan, err := autopilot.Inspect(root, id, time.Now())
	if err != nil {
		return err
	}
	var fingerprint string
	if plan.State == "ready" {
		if !autopilot.LockedBy(root, id, owner) {
			plan.State = "locked"
		} else if !caseAvailable(cases, id) || !dev.MatchesCase(plan.Project, id, filepath.Dir(cases)) {
			plan.State = "blocked"
		} else if git, e := dev.ReadLaunchState(plan.Project); e != nil {
			plan.State = "git_changed"
		} else {
			fingerprint = git.Fingerprint()
		}
	}
	return json.NewEncoder(out).Encode(struct {
		autopilot.Plan
		Git string `json:"git"`
	}{plan, fingerprint})
}

func previewQueue(root *os.Root, cases, id string, now func() time.Time) (autopilot.Decision, error) {
	return autopilot.PreviewQueue(root, id, now, func(project string) bool {
		eligible := func() bool { return dev.MatchesCase(project, id, filepath.Dir(cases)) && caseAvailable(cases, id) }
		if !eligible() {
			return false
		}
		state, err := dev.ReadLaunchState(project)
		return err == nil && state.Recheck() == nil && eligible()
	})
}

func dryRunQueueCommand(root *os.Root, cases string, args []string, out io.Writer) error {
	decision, recheck, err := selectCandidate(root, cases)
	if err != nil {
		return err
	}
	decision = autopilot.Confirm(decision, recheck)
	if decision.Action == "would_run" {
		if decision, err = checkUsage(root, decision); err != nil {
			return err
		}
	}
	return json.NewEncoder(out).Encode(decision)
}

// checkUsage turns a candidate into a wait while an AI it needs has almost no
// usage left. Nothing is recorded or held: the next turn simply looks again.
func checkUsage(root *os.Root, d autopilot.Decision) (autopilot.Decision, error) {
	until, err := usageWait(root, func() ([]allocate.Usage, error) {
		home, err := codexHome()
		if err != nil {
			return nil, err
		}
		return codexUsage(home, "codex")
	}, time.Now)
	if err != nil {
		return autopilot.Decision{}, err
	}
	if until.IsZero() {
		return d, nil
	}
	return autopilot.Decision{Action: "none", Why: "usage", Until: until.Local().Format(time.RFC3339), Skipped: d.Skipped}, nil
}

func caseAvailable(cases, id string) bool {
	store, e := casestore.Open(cases, id)
	if e != nil {
		return false
	}
	defer store.Close()
	for _, name := range []string{"relay/STOP", "relay/RUNNING", "relay/PENDING"} {
		if _, e := store.Read(name); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	return idleStore(store)
}

// During a delivery the host validates its own RUNNING and PENDING receipts.
func caseIdle(cases, id string) bool {
	store, e := casestore.Open(cases, id)
	if e != nil {
		return false
	}
	defer store.Close()
	if _, e = store.Read("relay/STOP"); !errors.Is(e, os.ErrNotExist) {
		return false
	}
	return idleStore(store)
}

func idleStore(store *casestore.Store) bool {
	status, e := editing.New(store).Observe()
	return e == nil && status.State == "active" && !status.Needs && status.Owner == nil
}

// The cases in done are passed over. The caller keeps root open through Confirm. Observe never acquires editing rights.
func selectCandidate(root *os.Root, cases string, done ...string) (autopilot.Decision, func() error, error) {
	d, project, verify, err := selectBoundInputs(root, cases, done...)
	return d, func() error {
		if e := verify(); e != nil {
			return e
		}
		guard, _ := autopilot.ScheduledReservation(root, d.Case, project)
		return guard()
	}, err
}

// Callers must also check controls. An owner must verify lock identity.
func selectBoundInputs(root *os.Root, cases string, done ...string) (autopilot.Decision, string, func() error, error) {
	var state dev.LaunchState
	var project string // Of the last accepted probe, which is the candidate.
	decision, verify, err := autopilot.PreviewBound(root, time.Now(), func(id, dir string) bool {
		if slices.Contains(done, id) || !caseAvailable(cases, id) || !dev.MatchesCase(dir, id, filepath.Dir(cases)) {
			return false
		}
		var e error
		state, e = dev.ReadLaunchState(dir)
		project = dir
		return e == nil
	})
	return decision, project, func() error {
		if e := state.Recheck(); e != nil {
			return e
		}
		if verify == nil || verify(time.Now()) != nil || !caseAvailable(cases, decision.Case) {
			return autopilot.ErrBlocked
		}
		return nil
	}, err
}

// stageCandidate exercises the ordinary schedule with an isolated reservation
// and simulated sink only. It is not wired to a live command or to a relay.
func stageCandidate(ctx context.Context, root *os.Root, cases string, reserve func() (func() error, error), permit func(string, string, int) bool, simulate func(context.Context, string, string, int) error) error {
	if ctx == nil || ctx.Err() != nil || root == nil || cases == "" {
		return autopilot.ErrBlocked
	}
	d, verify, err := selectCandidate(root, cases)
	if err != nil {
		return err
	}
	if d.Action != "would_run" {
		return autopilot.ErrBlocked
	}
	return autopilot.StageScheduled(ctx, d.Case, d.Mode, d.Minutes, verify, reserve, permit, simulate)
}

// sink is what a reserved turn hands over to. A simulation is watched closely.
// A relay stops by itself at a stop request, so while it works only a lost
// reservation or the time limit ends it by force.
type sink struct {
	outcome *autopilot.Outcome // Filled by run. Nil for a simulation.
	slack   time.Duration
	run     func(ctx context.Context, id, mode string, minutes int) error
}

// stageReserved is restricted to isolated simulations and has no CLI entry.
func stageReserved(ctx context.Context, root *os.Root, cases string, permit func(string, string, int) bool, simulate func(context.Context, string, string, int) error) error {
	if simulate == nil {
		return autopilot.ErrBlocked
	}
	return stageSink(ctx, root, cases, permit, func(autopilot.Decision, string) (sink, error) { return sink{run: simulate}, nil })
}

func stageSink(ctx context.Context, root *os.Root, cases string, permit func(string, string, int) bool, prepare func(autopilot.Decision, string) (sink, error), done ...string) error {
	if ctx == nil || ctx.Err() != nil || root == nil || cases == "" {
		return autopilot.ErrBlocked
	}
	folders, err := os.OpenRoot(cases)
	if err != nil {
		return autopilot.ErrBlocked
	}
	defer folders.Close()
	d, project, verify, err := selectBoundInputs(root, cases, done...)
	if err != nil {
		return err
	}
	if d.Action != "would_run" {
		return autopilot.ErrBlocked
	}
	to, err := prepare(d, project) // Bound to the selection by verify below.
	if err != nil {
		return err
	}
	guard, reserve := autopilot.ScheduledReservation(root, d.Case, project)
	return autopilot.StageScheduled(ctx, d.Case, d.Mode, d.Minutes, func() error {
		if err := verify(); err != nil {
			return err
		}
		return guard()
	}, reserve, permit, func(ctx context.Context, id, mode string, minutes int) error {
		run, owned, err := autopilot.LockedRun(root, id)
		if err != nil {
			return err
		}
		// The start record changes the inputs bound by verify, so only the
		// controls, the case and the reservation are rechecked from here.
		launched := false
		eligible := func() error {
			if launched && to.outcome != nil {
				return owned()
			}
			if !caseAvailable(cases, id) {
				return autopilot.ErrBlocked
			}
			return guard()
		}
		begin, end, hold := autopilot.ScheduledJournal(root, folders, d, project, to.outcome, time.Now)
		recorded := false
		err = autopilot.JournalScheduled(ctx, time.Duration(minutes)*time.Minute+to.slack, begin, eligible, func(c context.Context) error {
			launched = true
			return autopilot.SimulateWhileEligible(c, 250*time.Millisecond, eligible, func(c context.Context) error { return to.run(c, id, mode, minutes) })
		}, func(ok bool, elapsed time.Duration) error {
			e := end(ok, elapsed)
			recorded = e == nil
			return e
		}, hold)
		if onlyRelayHeld(err) && autopilot.ConfirmScheduledHold(root, id, run) != nil {
			return errors.Join(err, errors.New("保留記録を照合できません："+id))
		}
		if recorded && to.outcome != nil {
			err = errors.Join(err, autopilot.DropResult(root, run))
		}
		return err
	})
}

// relaySink starts the relay program in a job that ends with all its children.
// relay is the program and its leading arguments.
func relaySink(root *os.Root, cases string, relay []string) func(autopilot.Decision, string) (sink, error) {
	return func(d autopilot.Decision, project string) (sink, error) {
		if len(relay) == 0 || !filepath.IsAbs(relay[0]) {
			return sink{}, autopilot.ErrBlocked
		}
		args, err := autopilot.RelayArgs(root, d)
		if err != nil {
			return sink{}, err
		}
		o := &autopilot.Outcome{}
		return sink{outcome: o, slack: autopilot.RelaySlack, run: func(ctx context.Context, id, _ string, minutes int) error {
			run, owned, err := autopilot.LockedRun(root, id)
			if err != nil {
				return err
			}
			path, err := autopilot.PrepareResult(root, run)
			if err != nil {
				return err
			}
			extra := map[string]string{"AI_ORG_AUTOPILOT_RUN": run, "PYTHONUTF8": "1"}
			secret := ""
			if c, err := userToken(); err == nil {
				if s, ok := c.read(); ok { // Without one the ordinary login is used.
					secret = s.Token
					extra["CLAUDE_CODE_OAUTH_TOKEN"] = secret
				}
			}
			env := slices.DeleteFunc(os.Environ(), func(v string) bool {
				name, _, _ := strings.Cut(v, "=")
				_, replaced := extra[strings.ToUpper(name)]
				return replaced
			})
			for name, v := range extra {
				env = append(env, name+"="+v)
			}
			output := &tail{limit: 1500}
			err = awake(func() error {
				return dev.RunProbe(ctx, project, append(slices.Clone(relay), args(path)...), env, output, time.Duration(minutes)*time.Minute+autopilot.RelaySlack)
			})
			var exit dev.ExitError
			switch {
			case err == nil || errors.As(err, &exit):
				*o = autopilot.ReadOutcome(autopilot.TakeResult(root, run), int(exit), output.String())
			default:
				// It did not end by itself. The result may still name its relay.
				*o = autopilot.ReadOutcome(autopilot.TakeResult(root, run), 1, "")
				o.Kind, o.Reason, o.Exit, o.Continue = "interrupted", err.Error(), nil, false
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					o.Kind = "timeout"
				}
			}
			if secret != "" { // The journal and the hold are kept and shown.
				o.Reason = strings.ReplaceAll(o.Reason, secret, "[token]")
			}
			if err = owned(); err != nil {
				o.Continue = false
				return err // Someone else decides now. Everything stays as evidence.
			}
			if o.Notes, err = tidyRelay(cases, id, o.Relay); err != nil {
				if o.Continue {
					o.Kind = "cleanup_failed"
				}
				o.Continue = false
				o.Notes = append(o.Notes, "後片付けに失敗しました（"+err.Error()+"）。")
			}
			if !o.Continue {
				if err != nil && o.Kind == "blocked" {
					return errors.New("保留後の片付けに失敗しました：" + id)
				}
				if err == nil && o.Kind == "blocked" {
					return errRelayHeld
				}
				return errors.New("自動運転の中継が止まりました：" + o.Kind)
			}
			return nil
		}}, nil
	}
}

// tail keeps the last bytes of a stream.
type tail struct {
	limit int
	data  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if over := len(t.data) - t.limit; over > 0 {
		t.data = append(t.data[:0], t.data[over:]...)
	}
	return len(p), nil
}
func (t *tail) String() string { return strings.ToValidUTF8(string(t.data), "") }

// awake keeps the computer from sleeping while work runs on this thread.
func awake(work func() error) error {
	const continuous, system = 0x80000000, 1
	state := syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	state.Call(continuous | system)
	defer state.Call(continuous)
	return work()
}

// tidyRelay returns only what a finished relay left behind under its own run
// ID: its RUNNING mark and the claim carrying its name. Other owners are kept.
func tidyRelay(cases, id, run string) ([]string, error) {
	if run == "" {
		return nil, nil
	}
	store, err := casestore.Open(cases, id)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	var notes []string
	raw, err := store.Read("relay/RUNNING")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var mark struct{ Run string }
	if err == nil && json.Unmarshal(raw, &mark) == nil && mark.Run == run {
		if err = store.Remove("relay/RUNNING"); err != nil {
			return nil, err
		}
		notes = append(notes, "中継の実行中の印（RUNNING、"+run+"）を消しました。")
	}
	m := editing.New(store)
	owner, err := m.InspectOwner()
	if err != nil {
		return nil, err
	}
	if owner != nil && strings.HasSuffix(owner.Agent, " relay "+run) {
		if _, err = m.Recover(owner.Claim, "ai-org autopilot", "自動運転の中継 "+run+" が終わった後も、"+owner.Agent+" の編集権が残っていたため返却。"); err != nil {
			return nil, err
		}
		notes = append(notes, owner.Agent+" の編集権を返却しました（作業途中の変更は作業フォルダーに残っています）。")
	}
	return notes, nil
}

func recoverStale(root *os.Root, cases string) (string, error) {
	folders, err := os.OpenRoot(cases)
	if err != nil {
		return "review", err
	}
	defer folders.Close()
	return autopilot.RecoverStale(root, folders, time.Now, func(id, run string) ([]string, error) { return tidyRelay(cases, id, run) })
}

// turn is one whole scheduler turn. simulateTick has a simulated sink. It does
// one thing at most: settling a leftover run never starts another in the same
// turn.
func simulateTick(ctx context.Context, root *os.Root, cases string, permit func(string, string, int) bool, simulate func(context.Context, string, string, int) error) (autopilot.Decision, error) {
	if simulate == nil {
		return autopilot.Decision{}, autopilot.ErrBlocked
	}
	return turn(ctx, root, cases, permit, func(autopilot.Decision, string) (sink, error) { return sink{run: simulate}, nil })
}

func turn(ctx context.Context, root *os.Root, cases string, permit func(string, string, int) bool, prepare func(autopilot.Decision, string) (sink, error), done ...string) (autopilot.Decision, error) {
	if ctx == nil || ctx.Err() != nil || root == nil || cases == "" || permit == nil || prepare == nil {
		return autopilot.Decision{}, autopilot.ErrBlocked
	}
	d, _, err := selectCandidate(root, cases, done...)
	if err != nil {
		return autopilot.Decision{}, err
	}
	if d.Why != "stop" {
		// A global stop is reported first and leaves everything alone. A closed
		// window does not: settling starts nothing and returns the claim sooner.
		// A leftover run is settled even while there is room for another one.
		action, err := recoverStale(root, cases)
		if err != nil {
			return autopilot.Decision{}, err
		}
		if action == "recover" {
			return autopilot.Decision{Action: "recovered"}, nil
		}
	}
	if d.Action != "would_run" {
		return d, nil
	}
	if d, err = checkUsage(root, d); err != nil || d.Action != "would_run" {
		return d, err
	}
	ran := autopilot.Decision{}
	var outcome *autopilot.Outcome
	err = stageSink(ctx, root, cases, permit, func(d autopilot.Decision, project string) (sink, error) {
		to, err := prepare(d, project)
		run := to.run
		outcome = to.outcome
		to.run = func(ctx context.Context, id, mode string, minutes int) error {
			ran = autopilot.Decision{Action: "ran", Case: id, Mode: mode, Minutes: minutes, Skipped: d.Skipped}
			return run(ctx, id, mode, minutes)
		}
		return to, err
	}, done...)
	if outcome != nil && ran.Action == "ran" {
		ran.Why = outcome.Kind
	}
	return ran, err
}
