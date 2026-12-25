// Command claude-lead selects and drafts one independent implementation.
// Model output is untrusted text. Only the integration worker may review it
// and change the repository. No case data is included in a prompt.
package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type config struct {
	Data, Parent, Child, Request, CLI, Digest, Automation, Thread, State string
	// Lease means the integrating chat itself renews the Automation file on
	// every run. No other process refreshes it, so a dead chat stops the lead.
	Lease bool
}

var blocked = errors.New("blocked")

func exists(p string) bool { _, e := os.Lstat(p); return !os.IsNotExist(e) }
func (c config) available(id string) bool {
	a, e := os.OpenRoot(filepath.Join(c.Data, "autopilot"))
	if e != nil {
		return false
	}
	defer a.Close()
	if autopilot.Blocked(a, id) {
		return false
	}
	s, e := casestore.Open(filepath.Join(c.Data, "cases"), id)
	if e != nil {
		return false
	}
	defer s.Close()
	if info, err := os.Lstat(filepath.Join(c.Data, "cases", id, "TASK.json")); err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, f := range []string{"relay/STOP", "relay/RUNNING", "relay/PENDING"} {
		if _, e = s.Read(f); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	v, e := editing.New(s).Observe()
	if e != nil || v.Owner != nil || v.State != "active" || v.Phase != "active" {
		return false
	}
	if id == c.Parent {
		return c.Request != "" && v.RequestID != nil && *v.RequestID == c.Request && v.Direction == ""
	}
	return !v.Needs
}
func (c config) active() bool {
	if exists(c.State+".hold") || exists("STOP") {
		return false
	}
	raw, e := os.ReadFile(c.Automation)
	if e != nil {
		return false
	}
	status, thread := 0, 0
	for _, line := range strings.Split(string(raw), "\n") {
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "status":
			if strings.TrimSpace(val) != "\"ACTIVE\"" {
				return false
			}
			status++
		case "target_thread_id":
			if strings.TrimSpace(val) != "\""+c.Thread+"\"" {
				return false
			}
			thread++
		}
	}
	return status == 1 && thread == 1
}
func (c config) pulse() error {
	now := time.Now()
	source, limit := c.State+".watch", 3*time.Minute
	if c.Lease {
		source, limit = c.Automation, 12*time.Minute
	}
	seen, e := os.Lstat(source)
	if e != nil || !seen.Mode().IsRegular() || seen.ModTime().After(now) || now.Sub(seen.ModTime()) >= limit || !c.active() {
		return blocked
	}
	return os.WriteFile(c.State+".pulse", []byte(now.UTC().Format(time.RFC3339Nano)), 0600)
}

// Fixed synthetic specifications only. A rearm cannot repeat a receipt.
var catalog = map[string]string{
	"recovery": "Synthetic offline Go scheduler recovery. Implement pure package autopilot function RecoverPlan(lock []byte, age time.Duration, lockAlive, relayAlive bool) (action, id, run, day string). It decides what a scheduler tick may do about a leftover reservation, it never performs anything. action is one of none, wait, recover, review. Empty lock gives none. Lock that is not valid UTF8, over 65536 bytes, not exactly one JSON object, or has duplicate top level keys including escaped names: wait when age is negative or under one minute (it may be half written), otherwise review. A readable lock with lockAlive or relayAlive true gives wait. Otherwise require string fields case (case- plus 32 lowercase hex), run_id (1 to 64 letters digits underscore hyphen starting with letter or digit) and day (a real calendar date YYYY-MM-DD); all valid gives recover and returns them, anything missing or malformed gives review. id, run and day are empty unless action is recover. Extra fields are allowed. Never guess, never panic. Reuse existing uniqueObject([]byte) bool which reports a single JSON object without duplicate keys; do not redefine it. Standard library only, no IO, no tools, no goroutines.",
	"limits":   "Synthetic offline Go settings editor. Implement pure package autopilot function EditLimits(raw []byte, changes map[string]int, windows [][3]string) ([]byte, error). raw is the present settings object, empty meaning defaults. Existing parseLimits([]byte) (limits, error) validates a complete or partial object, applies defaults, and is authoritative; existing type limits has fields Windows []window without a tag, and int fields Runs max_runs_per_day, Minutes max_minutes_per_day, PerCase max_runs_per_case_per_day, Run run_minutes, Turn turn_minutes, Reviews max_reviews with those JSON tags; existing type window has string fields Start, End, Mode in that order without tags. Do not redefine any of them. Output keys must be exactly the lower case names windows, start, end, mode and the six tags, so do not marshal the untagged types directly. Reject with existing ErrBlocked when raw is invalid, when there is no change at all, when a key of changes is not one of the six integer tags, or when the result does not validate. nil windows keeps the present ones; a non nil empty slice clears them, meaning never run. Each window is start, end, mode. Return the complete settings as indented JSON that parseLimits accepts and that reads back identical, always writing windows as an array and never null. Never mutate inputs. Deterministic output. Standard library only, no IO, no tools.",
	"schedule": "Synthetic offline Go schedule editor. Implement two pure package autopilot functions: AddEntry(raw []byte, id, project string, task *string, mode string, rounds int) ([]byte, error) and RemoveEntry(raw []byte, id string) ([]byte, error). raw is a JSON object with an entries array; empty raw means no entries. Existing schedule([]byte) ([]entry, error) validates and is authoritative; existing type entry has fields Case, Project, Mode string, Enabled bool, Task *string, Rounds int, all without JSON tags. Do not redefine them. Output keys must be exactly lower case entries, case, project, task, mode, rounds, enabled, so do not marshal the untagged type directly. AddEntry replaces an entry of the same id and places the new one last, enabled, keeping every other entry in order with all its values; empty or nil task is written as null. RemoveEntry returns existing ErrNothing when the id is absent. Reject with existing ErrBlocked when raw or the result does not validate, or project is not absolute as reported by filepath.IsAbs. Always write entries as an array, never null. Output is indented JSON that schedule accepts. Never mutate inputs. Deterministic. Standard library only, no IO, no tools.",
	"journal":  "Synthetic offline Go simulation. Implement package autopilot function JournalScheduled(ctx context.Context, budget time.Duration, begin func() error, eligible func() error, simulate func(context.Context) error, end func(bool,time.Duration) error, hold func() error) error. Caller holds exclusive reservation. Reject nil inputs and budget outside 1ms..4h with existing ErrBlocked. Start timeout before eligible and begin. Check eligibility before begin and again after successful begin immediately before simulation, observe cancellation around checks. Never simulate if time expired or blocked. Begin once, on begin error return without simulation or end and request hold once because write may be partial. After successful begin always end exactly once, even on cancellation or panic in simulation (preserve panic after cleanup). Pass true only on successful simulation with active child context and final eligibility confirmation. Duration since function entry measured with monotonic clock. On unsuccessful result or end error request hold once. Preserve errors including hold and end via errors.Join. No retry, no background goroutines, never detach simulation, no tools, standard library only. All effects injected. Never authorize any real execution.",
	"monitor":  "Synthetic Go offline scheduler. Implement package autopilot function SimulateWhileEligible(ctx context.Context, interval time.Duration, check func()error, simulate func(context.Context)error) error. Caller already holds an exclusive reservation. Reject nil inputs or interval outside 1ms..1s with existing ErrBlocked. Check cancellation before and after a synchronous initial eligibility check, and again immediately before starting the simulation. During synchronous simulation monitor eligibility on a single ticker goroutine; first failure cancels the child context and ends monitoring. On simulation return stop and join the monitor before returning, even during panic unwinding. If still active do a final synchronous eligibility check. Return joined errors preserving simulation failure, parent cancellation and observed check failure; do not turn successful cleanup cancellation into failure. Never return while simulation is still running, no retries or additional calls after a detected stop. Checks may block briefly and are never concurrent with another check. Cooperative cancellation only. Standard library, no external IO, no tools, do not redefine ErrBlocked.",
	"owned":    "Synthetic Go offline reservation. Implement package autopilot function ScheduledGuard(observe func()(Controls,error), acquire func()(func()bool,func()bool,error)) (recheck func() error,reserve func()(func()error,error)). Serial use only. Assume existing Controls with bool fields Stopped, Held, Locked, Continuous and existing ErrBlocked, do not redefine. Reject missing callbacks, observation errors, any stop hold continuous lock. Before acquisition require no lock; after acquisition require lock present and owned callback true, checking ownership both before and after observation. Reserve can only attempt once and must recheck before acquisition. Acquire returns owned and release callbacks and error, propagate errors. On successful acquisition require both callbacks and immediate recheck, release on post-acquire failure if available, never release when acquire reported error. Returned release may only be attempted once, false maps to ErrBlocked, close guard permanently even on release failure. Never reuse after acquisition failure or release. No file access, no tools. Caller supplies identity-pinned ownership and conditional release.",
	"staged":   "Synthetic offline scheduler. Implement pure Go package autopilot function StageScheduled(ctx context.Context, id, mode string, minutes int, recheck func() error, reserve func() (func() error,error), permit func(string,string,int) bool, simulate func(context.Context,string,string,int) error) error. Validate lowercase case- plus 32 hex digits using existing validCaseID(string) bool, mode watch or unattended, minutes 1..240, context and all callbacks. Use existing ErrBlocked for malformed input, absent reservation release or denied permission. Check cancellation, recheck eligibility and obtain independent permission before reservation and again after acquiring it. Check cancellation before each callback and immediately before simulation. Reserve once; on success defer release exactly once on every exit, even cancellation, combine release and other errors with errors.Join. Propagate callback errors. Simulate once only if both gates pass. No retry, no goroutines, no IO or tools, no real scheduling, no execution authority. Standard library only. Do not redefine existing helpers.",
	"named":    "Synthetic Go offline scheduler. Implement pure package autopilot function ValidQueuePreview(raw []byte, id string) bool for a named queue response only. Require valid UTF8 up to 65536 bytes, exactly one JSON object, no unknown, duplicate decoded names, aliases, nulls or trailing value. Require exact case field equal to id, which must be case- then 32 lowercase hex digits. Allowed shapes: action would_run with case, mode unattended, integer minutes 1 through 240; or action none with case and why one of stopped, held, locked, schedule_conflict, interrupted, no_queue, uninitialized, changed, complete, outside, limit, blocked. No other fields in either shape. For reuse assume existing helpers nextDelim(*json.Decoder, json.Delim) bool, nextString(*json.Decoder) (string,bool), nextMinutes(*json.Decoder) bool (consumes integer 1..240 with UseNumber), validCaseID(string) bool, constant MaxPreviewBytes=65536. Do not redefine helpers. Pure validation only, no authorization, no IO, no tools, standard library only.",
	"preview":  "Synthetic offline scheduling fixture. Implement pure Go package autopilot function ValidPreview(raw []byte) bool. Require valid UTF8 up to 65536 bytes, one JSON object only, no trailing value, unknown fields, nulls, duplicate decoded names or case aliases. Only action, why, case, mode, minutes and skipped allowed. action required. For would_run require case, mode (watch or unattended) and integer minutes 1..240, forbid why. For none forbid mode and minutes, require why from stop, lock, outside, limit, no_candidate, blocked, git_changed. Require case only for blocked or git_changed and forbid it for other none reasons. If present skipped must be an array of case IDs. Every case ID is exactly case- followed by 32 lowercase hex digits. Do not authorize execution. Standard library only, no IO, tools or external calls.",
	"route":    "Synthetic Go offline launch inventory. Implement pure Go package autopilot function LaunchRoute(execute, arguments string) string that classifies one Windows scheduled task action without running or opening anything. Return exactly one of native, script, python or unknown. Take the program base name after removing one pair of surrounding double quotes, accept both slash directions, compare ASCII case insensitively. Return python when that name without an optional .exe is python, pythonw, py, pyw, python3 or python3. followed by digits, or when any argument token after quote-aware splitting has such a base name or ends in .py or .pyw. Otherwise return script for powershell, pwsh, cmd, wscript or cscript with optional .exe and for programs ending in .cmd, .bat, .ps1, .vbs or .js, because their contents are not visible here. Otherwise return native only for a fully qualified drive path ending in .exe. Return unknown for empty or relative programs, NUL or control characters, invalid UTF8, unbalanced quotes or either input over 8192 bytes. This is an inventory label, not evidence that a route is free of an interpreter. Standard library only.",
	"issuer":   "Synthetic Go offline scheduling service. Implement pure Go package autopilot function ParseIssuer(raw []byte) (ed25519.PublicKey, bool) to read a pinned approval issuer record. Require valid UTF8 of at most 1024 bytes holding exactly one JSON object with exactly the fields version equal integer 1, algorithm equal string ed25519, and key as canonical padded standard base64 of exactly 32 bytes. Reject null, wrong types, unknown or missing fields, duplicated decoded names including escaped ones, trailing content, noncanonical base64 including line breaks and nonzero trailing bits, and an all zero key. Return an independent copy, or nil and false on failure. Never accept a private key or generate one. This reads a public value only and establishes no trust. No filesystem, network, tools or model calls. Standard library only.",
	"bundle":   "Synthetic Go offline scheduling service. Implement pure Go package autopilot function ReadGrantBundle(r io.Reader) (ticket,window,signature []byte, err error) to decode one bounded binary stdin frame for a signed approval. Exact ASCII header QGB1 followed by 2 uint32 big-endian lengths for ticket and window (each 1..4096), raw ticket then raw window then exactly 64 bytes detached signature then EOF. Reject truncation, trailing content, nil reader, read errors. Return nil slices on failure; bound allocations before reading bodies. No filesystem, tools, network, model calls, parsing payload or verification; signed bytes remain unchanged. Standard library only.",
	"origin":   "Implement synthetic offline queue approval verification in Go package autopilot. Function VerifiedGrant(key ed25519.PublicKey, ticket, window, signature []byte) ([]byte, []byte, bool) checks a detached signature with the standard library crypto/ed25519 only. Trusted pinned public key comes separately from the caller. Verify exact bytes of ASCII queue-grant-v1: followed by ticket then window, each prefixed by its uint32 big endian byte length. Require each length 1..4096, valid key and signature lengths before calling Verify. Return independent copies of the two verified byte slices on success, nil nil false on failure. No key generation, signing, IO, parsing, tools or third-party libraries. This checks origin only, not content or authorization.",
	"grant":    "Synthetic offline scheduler. Implement pure Go package autopilot function ValidateWindow(raw []byte, expected string, now time.Time) bool. Require exactly one JSON object with exactly fields scope matching nonempty expected, starts and expires as strict whole second UTC strings YYYY-MM-DDTHH:MM:SSZ and revoked equal boolean false. Require starts <= now < expires and nonzero now. Reject duplicated decoded keys, invalid UTF8, null, unknown fields, extra content or >4096 bytes. Only checks scope/time, never establishes authenticity. Standard library only.",
	"intent":   "Implement pure Go package autopilot function QueueIntent(job,project,revision,digest string,index int)(string,error). Produce a stable scope for manual approval by canonical length-prefixing each UTF8 field and decimal index with byte lengths and colon, prefixed by fixed literal queue-v1: then SHA256 lower hex. Reject empty, NUL, invalid UTF8 or over 4096 byte fields, digest not exactly 64 lower hex, negative index. This is a comparison key, not proof of approval.",
	"dispatch": "Implement pure Go package autopilot function ParseQueueTick(args []string) (id string, preview bool, ok bool) as a shared strict command parser. Accept tick followed by exactly one --queue ID pair and exactly one of --dry-run (preview) or --log (execution request only), in either order. ID is case- followed by exactly 32 lower hex digits. No other options, combined flags, whitespace, aliases, duplicate flags or trailing arguments. Reject with empty ID and false flags. Parsing never authorizes execution.",
	"receipt":  "Implement pure Go package autopilot function VerifyStepApproval(raw []byte, digest string,index int) bool to bind an independent approval to a queue step. Require exactly one JSON object with exactly fields digest matching the expected 64 lowercase hex digits and index matching expected nonnegative integer, and approved equal to boolean true. Reject null, unknown keys, duplicate keys including escaped names, invalid UTF8, trailing content and over 4096 bytes.",
}

func prompt(ids []string) string {
	s := "You are the lead for an isolated synthetic scheduler. Choose the highest priority offered job and implement it. Return a single compact JSON object, exactly two string fields choice (offered ID) and proposal (Go source with a short rationale as Go comment), no markdown. Standard library only, no main function, tools, file or network access.\n"
	for _, id := range ids {
		s += id + ": " + catalog[id] + "\n"
	}
	return s
}
func reserve(path string, raw []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(raw); e != nil {
		return e
	}
	return f.Sync()
}
func (c config) ready() bool { return c.active() && c.available(c.Parent) && c.available(c.Child) }
func (c config) invoke(ctx context.Context, q string) (string, error) {
	dir, e := os.MkdirTemp("", "isolated-lead-")
	if e != nil {
		return "", blocked
	}
	defer os.Remove(dir)
	cmd := exec.CommandContext(ctx, c.CLI, "-p", q, "--tools", "", "--strict-mcp-config", "--no-session-persistence", "--setting-sources", "", "--output-format", "json")
	cmd.Dir = dir
	for _, k := range []string{"USERPROFILE", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP", "SYSTEMROOT", "SYSTEMDRIVE", "COMSPEC", "PATH", "HOMEDRIVE", "HOMEPATH", "USERNAME"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if !c.ready() || ctx.Err() != nil {
		return "", blocked
	}
	b, e := cmd.Output()
	var r struct {
		IsError *bool `json:"is_error"`
		Result  string
	}
	if e != nil || json.Unmarshal(b, &r) != nil || r.IsError == nil || *r.IsError {
		return "", blocked
	}
	return r.Result, nil
}

func (c config) dispatch(ids []string, send func(context.Context, string) (string, error)) error {
	if len(ids) == 0 || !c.ready() {
		return blocked
	}
	if reserve("pending", []byte(time.Now().UTC().Format(time.RFC3339Nano))) != nil {
		return blocked
	}
	// Never clear a reservation here, including on interruption.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	interrupted := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if !c.ready() || c.pulse() != nil {
					interrupted = true
					cancel()
					return
				}
			}
		}
	}()
	raw, e := send(ctx, prompt(ids))
	cancel()
	<-done
	if interrupted || e != nil || !c.ready() {
		return blocked
	}
	id, proposal, e := parseChoice(raw, ids)
	if e != nil {
		return blocked
	}
	if e = reserve(id+".proposal.txt", []byte(proposal)); e != nil {
		return e
	}
	return reserve("ready", []byte(id))
}

func (c config) tick() error {
	if e := c.pulse(); e != nil {
		return e
	}
	if exists("pending") || exists("ready") || exists("failed") || !exists("armed") {
		return nil
	}
	var ids []string
	for _, id := range []string{"dispatch", "receipt", "grant", "intent", "origin", "bundle", "issuer", "route", "preview", "named", "staged", "owned", "monitor", "journal", "recovery", "limits", "schedule"} {
		if !exists(id+".proposal.txt") && !exists(id+".done") {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || !c.ready() {
		return nil
	}
	if !filepath.IsAbs(c.CLI) || !strings.EqualFold(filepath.Base(c.CLI), "claude.exe") {
		return blocked
	}
	b, e := os.ReadFile(c.CLI)
	if e != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != c.Digest {
		return blocked
	}
	return c.dispatch(ids, c.invoke)
}
func main() {
	exe, e := os.Executable()
	if e != nil || os.Chdir(filepath.Dir(exe)) != nil {
		os.Exit(2)
	}
	b, e := os.ReadFile("lead.json")
	var c config
	if e != nil || json.Unmarshal(b, &c) != nil {
		os.Exit(2)
	}
	if c.tick() != nil {
		if exists("pending") && !exists("ready") {
			_ = reserve("failed", []byte("review required"))
		}
		os.Exit(1)
	}
}
