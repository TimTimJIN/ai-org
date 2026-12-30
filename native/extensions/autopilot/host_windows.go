package autopilot

import (
	"ai-org/native/internal/receipt"
	"ai-org/native/internal/releasejournal"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// QueueHost runs one explicit step. The caller owns case/relay permissions,
// rechecks project identity and supplies the transport. There is no default
// endpoint. The transport must persist its independent result before returning.
type QueueHost struct {
	Root, Cases *os.Root
	Case        string
	Now         func() time.Time
	Ready       func(project string) bool
	Run         func(context.Context, Invocation) (string, error)
}
type Invocation struct {
	permit                                     func() bool
	Case, Project, Step, Task, Run, ResultPath string
	Minutes, MaxReviews, TurnMinutes           int
}

func exclusiveRecord(root *os.Root, name string, data []byte) (os.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, ErrBlocked
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return nil, ErrBlocked
	}
	if _, e = f.Write(data); e != nil || f.Sync() != nil {
		return nil, ErrBlocked
	}
	return st, nil
}

// releaseSlot retries because another turn may be reading the slot at that moment.
func releaseSlot(root *os.Root, name string, original os.FileInfo, lock []byte) bool {
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if receipt.Release(root, name, original, lock) {
			return true
		}
		if st, e := root.Lstat(name); e != nil || !os.SameFile(st, original) || time.Now().After(end) {
			return false // Gone or replaced: not ours any more.
		}
	}
}

// switching reports whether the installed version is being replaced, or was left
// half replaced. It is asked after the reservation exists, because the switch
// writes its records first and looks for reservations afterwards. Data without
// an installed version has nothing to switch.
func switching(root *os.Root) bool {
	raw, e := os.ReadFile(filepath.Join(filepath.Dir(root.Name()), "ai-org-home.txt"))
	if errors.Is(e, os.ErrNotExist) {
		return false
	}
	home := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	if e != nil || !filepath.IsAbs(home) {
		return true
	}
	for _, name := range []string{"release.lock", "release-pending.json"} {
		if _, e = os.Lstat(filepath.Join(filepath.Dir(home), name)); !errors.Is(e, os.ErrNotExist) {
			return true
		}
	}
	return releasejournal.Blocked(filepath.Dir(home))
}

// acquire reserves the scheduler for a queue run, which tolerates no other run.
func (h QueueHost) acquire(at time.Time, run, result string) (owned, release func() bool, err error) {
	return h.acquireSlot(slots[0], "", 1, at, run, result)
}

// acquireSlot creates one slot and then looks at the others. Of two processes that
// do so at once, at least the later one sees the other and gives its slot back.
func (h QueueHost) acquireSlot(name, project string, parallel int, at time.Time, run, result string) (owned, release func() bool, err error) {
	proc, e := syscall.GetCurrentProcess()
	var created, exit, kernel, user syscall.Filetime
	if e != nil || syscall.GetProcessTimes(proc, &created, &exit, &kernel, &user) != nil {
		return nil, nil, ErrBlocked
	}
	started := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	lock, e := json.Marshal(map[string]any{"case": h.Case, "run_id": run, "pid": os.Getpid(), "started": started, "day": at.Format("2006-01-02"), "at": at.Format("2006-01-02T15:04:05"), "result_file": result, "project": project})
	if e != nil {
		return nil, nil, ErrBlocked
	}
	original, e := exclusiveRecord(h.Root, name, lock)
	if e != nil {
		return nil, nil, ErrBlocked
	}
	owned = func() bool {
		f := receipt.Pin(h.Root, name, original, lock)
		return f != nil && f.Close() == nil
	}
	release = func() bool { return releaseSlot(h.Root, name, original, lock) }
	others := slices.DeleteFunc(taken(h.Root), func(s slot) bool { return s.name == name })
	if occupied(others, h.Case, project, parallel) || switching(h.Root) {
		release()
		return nil, nil, ErrBlocked
	}
	return owned, release, nil
}

// Drain advances only within the initially selected queue. A pause or
// replacement returns the number of confirmed steps and an error.
func (h QueueHost) Drain(ctx context.Context) (int, error) {
	if h.Root == nil || h.Now == nil || ctx.Err() != nil || Blocked(h.Root, h.Case) {
		return 0, ErrBlocked
	}
	plan, err := Inspect(h.Root, h.Case, h.Now())
	if err != nil {
		return 0, err
	}
	if plan.State == "complete" {
		return 0, nil
	}
	confirmed := 0
	for plan.Remaining > 0 && plan.State == "ready" {
		want := Position{Digest: plan.Digest, Next: plan.Next}
		if _, err = h.execute(ctx, &want); err != nil {
			return confirmed, err
		}
		confirmed++
		if plan.Remaining == 1 {
			return confirmed, nil
		}
		plan.Next++
		plan.Remaining--
	}
	return confirmed, ErrBlocked
}

func (h QueueHost) Execute(ctx context.Context) (Position, error) { return h.execute(ctx, nil) }

func (h QueueHost) execute(ctx context.Context, expected *Position) (pos Position, err error) {
	if h.Root == nil || h.Cases == nil || h.Now == nil || h.Ready == nil || h.Run == nil || ctx.Err() != nil || Blocked(h.Root, h.Case) {
		return Position{}, ErrBlocked
	}
	at := h.Now()
	plan, e := Inspect(h.Root, h.Case, at)
	if expected != nil && (plan.Next != expected.Next || plan.Digest != expected.Digest) {
		return Position{}, ErrBlocked
	}
	if e != nil || plan.State != "ready" || !h.Ready(plan.Project) || ctx.Err() != nil || Blocked(h.Root, h.Case) {
		return Position{}, ErrBlocked
	}
	job, e := h.invocation(plan, at)
	if e != nil {
		return Position{}, e
	}
	owned, release, e := h.acquire(at, job.Run, job.ResultPath)
	if e != nil {
		return Position{}, e
	}
	defer func() {
		if !release() {
			err = errors.Join(err, ErrBlocked)
		}
	}()
	ready := func(project string) bool {
		return ctx.Err() == nil && owned() && h.Ready(project) && ctx.Err() == nil && owned()
	}
	pid := os.Getpid()
	if _, e = SavePending(h.Root, h.Case, job.Run, pid, plan, h.Now, ready); e != nil {
		return Position{}, e
	}
	if _, e = BeginPending(h.Root, h.Cases, h.Case, job.Run, pid, plan, h.Now, ready); e != nil {
		return Position{}, e
	}
	day := "runs/" + at.Format("2006-01-02") + ".jsonl"
	daily, e := read(h.Root, day, "")
	if e != nil {
		return Position{}, ErrBlocked
	}
	start := matchingStart(daily, endRecord{Case: job.Case, Run: job.Run, Day: at.Format("2006-01-02"), Step: job.Step, Mode: "unattended"})
	if start == nil {
		return Position{}, ErrBlocked
	}
	return h.dispatch(ctx, job, at, plan, ready, owned, start)
}

func (h QueueHost) invocation(p Plan, at time.Time) (Invocation, error) {
	var q queue
	raw, e := read(h.Root, "queue-"+h.Case+".json", "")
	digest := sha256.Sum256(raw)
	if e != nil || hex.EncodeToString(digest[:]) != p.Digest || decode(raw, &q) != nil || !q.validFor(h.Case) || p.Next < 0 || p.Next >= len(q.Steps) || q.Steps[p.Next].ID != p.Step {
		return Invocation{}, ErrBlocked
	}
	config, e := read(h.Root, "limits.json", "{}")
	l, err := parseLimits(config)
	if err != nil || e != nil {
		return Invocation{}, ErrBlocked
	}
	var nonce [12]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return Invocation{}, ErrBlocked
	}
	run := at.Format("20060102-150405") + "-" + hex.EncodeToString(nonce[:])
	if e = h.Root.MkdirAll("results", 0700); e != nil {
		return Invocation{}, ErrBlocked
	}
	st, e := h.Root.Lstat("results")
	if e != nil || !st.IsDir() || !filepath.IsAbs(h.Root.Name()) {
		return Invocation{}, ErrBlocked
	}
	minutes := min(l.Run, p.Budget)
	return Invocation{Case: h.Case, Step: p.Step, Task: q.Steps[p.Next].Task, Project: q.Project, Run: run, ResultPath: filepath.Join(h.Root.Name(), "results", run+".json"), Minutes: minutes, MaxReviews: l.Reviews, TurnMinutes: min(minutes, l.Turn)}, nil
}

func (h QueueHost) canLaunch(job Invocation, at, now time.Time, p Plan) bool {
	root := h.Root
	c, e := ObserveControls(root, job.Case)
	if e != nil || c.Stopped || c.Held || c.Continuous || !c.Locked || present(root, "results/"+job.Run+".json") {
		return false
	}
	day := at.Format("2006-01-02")
	if now.Before(at) || now.Format("2006-01-02") != day {
		return false
	}
	raw, e := read(root, "limits.json", "{}")
	l, err := parseLimits(raw)
	if e != nil || err != nil || l.mode(now) != "unattended" || min(l.Run, p.Budget) != job.Minutes || l.Reviews != job.MaxReviews || min(l.Turn, job.Minutes) != job.TurnMinutes {
		return false
	}
	scheduleRaw, e := read(root, "schedule.json", `{"entries":[]}`)
	entries, err := schedule(scheduleRaw)
	if e != nil || err != nil {
		return false
	}
	for _, item := range entries {
		if item.Case == job.Case {
			return false
		}
	}
	return h.reservedJob(job, p) && h.validStart(job, day, l)
}

func (h QueueHost) reservedJob(job Invocation, p Plan) bool {
	root := h.Root
	raw, e := read(root, "queue-"+job.Case+".json", "")
	digest := sha256.Sum256(raw)
	if e != nil || hex.EncodeToString(digest[:]) != p.Digest {
		return false
	}
	state := "queue-" + job.Case + ".state.json"
	raw, e = read(root, state, "")
	var cur cursor
	if e != nil || !uniqueObject(raw) || decode(raw, &cur) != nil || cur.Digest != p.Digest || cur.Next == nil || *cur.Next != p.Next || cur.Pending == nil || *cur.Pending != job.Run || present(root, state+".committing") {
		return false
	}
	return true
}

func (h QueueHost) validStart(job Invocation, day string, l limits) bool {
	raw, e := read(h.Root, "runs/"+day+".jsonl", "")
	start := matchingStart(raw, endRecord{Run: job.Run, Case: h.Case, Day: day, Step: job.Step, Mode: "unattended"})
	if e != nil || start == nil {
		return false
	}
	n, m, byCase, e := usage(raw, day, l)
	if e != nil || n > l.Runs || m-l.Run+job.Minutes > l.Minutes || byCase[job.Case] > l.PerCase {
		return false
	}
	mirror, e := read(h.Cases, job.Case+"/"+caseJournal, "")
	return e == nil && acceptRecord(mirror, job.Case, job.Run, start)
}

func (h QueueHost) dispatch(ctx context.Context, job Invocation, at time.Time, p Plan, ready func(string) bool, owned func() bool, start []byte) (Position, error) {
	var relay string
	var err error
	code := 1
	budget := time.Duration(job.Minutes) * time.Minute
	launched := at
	if ready(job.Project) && h.canLaunch(job, at, h.Now(), p) && owned() && ctx.Err() == nil {
		// Account for reservation and journal work on both wall and monotonic clocks.
		launched = h.Now()
		elapsed := max(launched.Sub(at), launched.Round(0).Sub(at.Round(0)))
		if !launched.Round(0).Before(at.Round(0)) && !launched.Before(at) && elapsed < budget {
			child, cancel := context.WithTimeout(ctx, budget-elapsed)
			// Recheck against the actual launch sample. The reservation may
			// have crossed a window or lost its owner while reading journals.
			if child.Err() == nil && h.canLaunch(job, at, launched, p) && owned() && child.Err() == nil {
				job.permit = func() bool {
					now := h.Now()
					used := max(now.Sub(at), now.Round(0).Sub(at.Round(0)))
					return child.Err() == nil && !now.Before(launched) && !now.Round(0).Before(launched.Round(0)) && used < budget && h.canLaunch(job, at, now, p) && owned() && child.Err() == nil
				}
				relay, err = h.Run(child, job)
				if err == nil && child.Err() == nil {
					code = 0
				}
			}
			cancel()
		}
	}
	if !owned() {
		return Position{}, ErrBlocked
	}
	c := Completion{Case: h.Case, Run: job.Run, Relay: relay, Step: job.Step, Digest: p.Digest, Index: p.Next, Exit: &code}
	_, e := CompletedCursor(h.Root, c)
	ok := e == nil && ctx.Err() == nil && ready(job.Project)
	end := h.Now()
	elapsed := max(end.Sub(at), end.Round(0).Sub(at.Round(0)))
	ok = ok && !end.Before(launched) && !end.Round(0).Before(launched.Round(0)) && elapsed < budget
	if !owned() {
		return Position{}, ErrBlocked
	}
	if !ok {
		if e = h.hold(job); e != nil {
			return Position{}, e
		}
	}
	kind := "interrupted"
	if ok {
		kind = "done"
	}
	if !stepID.MatchString(relay) {
		relay = ""
	}
	row, e := json.Marshal(map[string]any{"event": "end", "case": h.Case, "day": at.Format("2006-01-02"), "at": end.Format("2006-01-02T15:04:05"), "run_id": job.Run, "step": job.Step, "mode": "unattended", "exit_code": code, "relay_run_id": relay, "hold": !ok, "kind": kind, "minutes": max(0, int(elapsed.Round(time.Minute)/time.Minute))})
	if e != nil || !owned() || EndPending(h.Root, h.Cases, h.Case, job.Run, os.Getpid(), row) != nil || !ok {
		return Position{}, ErrBlocked
	}
	return savePaired(h.Root, h.Cases, c, os.Getpid(), func() bool { return ready(job.Project) }, journalPair{start, row})
}

func (h QueueHost) hold(job Invocation) error {
	return h.holdFor(job, "interrupted", "Check reservation and relay before resuming")
}

func (h QueueHost) holdFor(job Invocation, kind, reason string) error {
	if e := h.Root.MkdirAll("holds", 0700); e != nil {
		return ErrBlocked
	}
	if st, e := h.Root.Lstat("holds"); e != nil || !st.IsDir() {
		return ErrBlocked
	}
	name := "holds/" + job.Case + ".json"
	if present(h.Root, name) {
		return nil
	}
	row, e := json.Marshal(map[string]string{"case": job.Case, "kind": kind, "reason": reason, "run_id": job.Run, "at": h.Now().Format("2006-01-02T15:04:05")})
	if e != nil {
		return ErrBlocked
	}
	_, e = exclusiveRecord(h.Root, name, row)
	return e
}

// ScheduledReservation binds the ordinary scheduler to the same exclusive
// file and identity-checked release as queue operations. No relay is started.
// Before it is made, any run that rules this one out counts as the lock. After
// that, later runs give way to this one, so only its own slot counts.
func ScheduledReservation(root *os.Root, id, project string) (func() error, func() (func() error, error)) {
	mine := ""
	return ScheduledGuard(func() (Controls, error) {
		c, err := ObserveControls(root, id)
		if err != nil {
			return c, err
		}
		if mine != "" {
			c.Locked = present(root, mine)
			return c, nil
		}
		parallel, err := parallelLimit(root)
		c.Locked = err != nil || project == "" || occupied(taken(root), id, project, parallel)
		return c, nil
	}, func() (func() bool, func() bool, error) {
		parallel, err := parallelLimit(root)
		if err != nil {
			return nil, nil, err
		}
		var nonce [12]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, nil, err
		}
		at := time.Now()
		run := at.Format("20060102-150405") + "-" + hex.EncodeToString(nonce[:])
		for _, name := range slots {
			if present(root, name) {
				continue
			}
			owned, release, err := (QueueHost{Root: root, Case: id}).acquireSlot(name, project, parallel, at, run, filepath.Join(root.Name(), "results", run+".json"))
			if err == nil {
				mine = name
			}
			return owned, release, err
		}
		return nil, nil, ErrBlocked
	})
}
