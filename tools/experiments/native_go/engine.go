package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

const maxBytes = 200000

var recordID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type failure struct{ kind, message string }

func (f *failure) Error() string { return f.kind + ": " + f.message }
func valueErr(m string) *failure { return &failure{"value", m} }

type object = map[string]any

// ---- Python-compatible primitives -------------------------------------------------------

// pyIsSpace mirrors str.isspace() for str.strip(): Go's unicode.IsSpace lacks U+001C..U+001F.
func pyIsSpace(r rune) bool {
	switch {
	case r >= 0x1c && r <= 0x1f:
		return true
	case r == ' ', r >= '\t' && r <= '\r', r == 0x85, r == 0xa0, r == 0x1680,
		r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

func pyStrip(s string) string { return strings.TrimFunc(s, pyIsSpace) }

func textLength(s string) int {
	return utf8.RuneCountInString(s) - strings.Count(s, "\x00z") - 5*strings.Count(s, "\x00s")
}

// pyLoads mirrors json.loads(bytes.decode("utf-8")): UTF-8 errors and a BOM are separate kinds.
func pyLoads(raw []byte) (any, *failure) {
	if !utf8.Valid(raw) {
		return nil, &failure{"unicode", ""}
	}
	dec := json.NewDecoder(bytes.NewReader(protect(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, &failure{"json", ""}
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, &failure{"json", ""}
	}
	return normalized(v), nil
}

// ---- the port of CaseEditing -------------------------------------------------------------

func stamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00") }

type caseFiles struct {
	fresh          string
	control, owner []byte // nil = absent
	saved          object // control written by this operation
	ownerAfter     any    // nil = unchanged
}

func str(m object, key string) (string, bool) { s, ok := m[key].(string); return s, ok }

func (c *caseFiles) current() (object, *failure) {
	if c.owner == nil {
		return nil, nil
	}
	if c.ownerAfter == "absent" {
		return nil, nil
	}
	v, err := pyLoads(c.owner)
	if err != nil {
		return nil, err
	}
	owner, ok := v.(object)
	if ok {
		for _, key := range []string{"agent", "proof", "since", "claim_id"} {
			if _, isStr := str(owner, key); !isStr {
				ok = false
			}
		}
	}
	if !ok {
		return nil, valueErr("編集権の記録を読み取れません。作業状況を確認してください。")
	}
	return owner, nil
}

func (c *caseFiles) workControl() (object, *failure) {
	if c.saved != nil {
		return copyObj(c.saved), nil
	}
	if c.control == nil {
		return object{"state": "active", "direction": ""}, nil
	}
	if len(c.control) > maxBytes {
		return nil, valueErr("ファイルが200KBを超えています。")
	}
	v, err := pyLoads(c.control)
	if err != nil {
		return nil, err
	}
	bad := valueErr("停止・再開の記録が不正です。作業前に状態を確認してください。")
	state, ok := v.(object)
	if !ok {
		return nil, bad
	}
	if s, _ := str(state, "state"); s != "active" && s != "paused" {
		return nil, bad
	}
	if _, ok := str(state, "direction"); !ok {
		return nil, bad
	}
	if rid, ok := str(state, "request_id"); !ok || !recordID.MatchString(rid) {
		return nil, bad
	}
	if _, ok := str(state, "requested_at"); !ok {
		return nil, bad
	}
	for _, field := range []string{"ack", "confirmation"} {
		if item, present := state[field]; present && item != nil {
			m, isObj := item.(object)
			if !isObj {
				return nil, bad
			}
			for _, key := range []string{"agent", "at", "claim_id"} {
				if _, ok := str(m, key); !ok {
					return nil, bad
				}
			}
		}
	}
	return state, nil
}

func (c *caseFiles) controlView() (object, *failure) {
	state, err := c.workControl()
	if err != nil {
		return nil, err
	}
	owner, err := c.current()
	if err != nil {
		return nil, err
	}
	phase := "active"
	if state["state"] == "paused" {
		ack, _ := state["ack"].(object)
		if ack != nil && (owner == nil || ack["claim_id"] == owner["claim_id"]) {
			phase = "acknowledged"
		} else if owner != nil {
			phase = "pending"
		} else {
			phase = "unassigned"
		}
	}
	_, resumed := state["resumed_at"]
	needs := false
	if phase == "active" && resumed {
		conf, _ := state["confirmation"].(object)
		needs = owner == nil || conf == nil || conf["claim_id"] != owner["claim_id"]
	}
	view := copyObj(state)
	view["phase"] = phase
	view["needs_direction_confirmation"] = needs
	return view, nil
}

func (c *caseFiles) save(state object) *failure {
	encoded, lone := restore(savedJSON(state))
	if lone {
		return &failure{"unicode", ""}
	}
	if len(encoded) > maxBytes {
		return valueErr("保存する記録が200KBを超えています。内容を分けてください。")
	}
	c.saved = state
	return nil
}

func (c *caseFiles) requireOwner(token string) (object, *failure) {
	owner, err := c.current()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(token))
	proof := hex.EncodeToString(sum[:])
	if owner != nil {
		if p := owner["proof"].(string); !isASCII(p) {
			return nil, &failure{"type", ""} // secrets.compare_digest(str, str) with non-ASCII
		}
	}
	if owner == nil || subtle.ConstantTimeCompare([]byte(owner["proof"].(string)), []byte(proof)) != 1 {
		return nil, valueErr("この作業の編集権を確認できません。")
	}
	return owner, nil
}

func (c *caseFiles) run(op string, args map[string]string) (object, *failure) {
	switch op {
	case "view":
		return c.controlView()
	case "acquire":
		agent := pyStrip(args["agent"])
		if agent == "" || textLength(agent) > 100 {
			return nil, valueErr("担当とセッションを100文字以内で指定してください。")
		}
		state, err := c.workControl()
		if err != nil {
			return nil, err
		}
		if state["state"] != "active" {
			return nil, valueErr("案件は停止中です。画面からの再開を待ってください。")
		}
		owner, err := c.current()
		if err != nil {
			return nil, err
		}
		if owner != nil {
			return nil, valueErr(fmt.Sprintf("編集権は %s が保持しています。", owner["agent"]))
		}
		if strings.Contains(agent, "\x00s") {
			return nil, &failure{"unicode", ""}
		}
		c.ownerAfter = object{"agent": agent}
		return nil, nil
	case "request_pause":
		state, err := c.workControl()
		if err != nil {
			return nil, err
		}
		if state["state"] != "active" {
			return nil, valueErr("この案件にはすでに停止要求があります。")
		}
		state["state"], state["request_id"], state["requested_at"], state["ack"] = "paused", c.fresh, stamp(), nil
		if err := c.save(state); err != nil {
			return nil, err
		}
		return c.controlView()
	case "acknowledge_pause":
		owner, err := c.requireOwner(args["token"])
		if err != nil {
			return nil, err
		}
		state, err := c.controlView()
		if err != nil {
			return nil, err
		}
		if state["phase"] != "pending" || state["request_id"] != args["request_id"] {
			return nil, valueErr("現在の停止要求と一致しないか、すでに停止報告があります。")
		}
		delete(state, "phase")
		delete(state, "needs_direction_confirmation")
		state["ack"] = object{"agent": owner["agent"], "at": stamp(), "claim_id": owner["claim_id"]}
		if err := c.save(state); err != nil {
			return nil, err
		}
		return c.controlView()
	case "resume":
		direction := pyStrip(args["direction"])
		if textLength(direction) > 12000 {
			return nil, valueErr("再開時の方針は12,000文字以内で入力してください。")
		}
		state, err := c.controlView()
		if err != nil {
			return nil, err
		}
		if (state["phase"] != "acknowledged" && state["phase"] != "unassigned") || state["request_id"] != args["request_id"] {
			return nil, valueErr("現在の停止状態を更新し、担当の停止報告を確認してください。")
		}
		delete(state, "phase")
		delete(state, "needs_direction_confirmation")
		if direction == "" {
			direction = state["direction"].(string)
		}
		state["state"], state["resumed_at"], state["direction"], state["confirmation"] = "active", stamp(), direction, nil
		if err := c.save(state); err != nil {
			return nil, err
		}
		return c.controlView()
	case "confirm_direction":
		owner, err := c.requireOwner(args["token"])
		if err != nil {
			return nil, err
		}
		state, err := c.workControl()
		if err != nil {
			return nil, err
		}
		_, resumed := state["resumed_at"]
		if state["state"] != "active" || !resumed || state["request_id"] != args["request_id"] {
			return nil, valueErr("再開時の方針が更新されたか、案件が停止中です。最新状態を確認してください。")
		}
		conf, _ := state["confirmation"].(object)
		if conf == nil || conf["claim_id"] != owner["claim_id"] {
			state["confirmation"] = object{"agent": owner["agent"], "at": stamp(), "claim_id": owner["claim_id"]}
			if err := c.save(state); err != nil {
				return nil, err
			}
		}
		return c.controlView()
	case "release":
		if _, err := c.requireOwner(args["token"]); err != nil {
			return nil, err
		}
		view, err := c.controlView()
		if err != nil {
			return nil, err
		}
		if view["phase"] == "pending" {
			return nil, valueErr("編集権を返す前に、書き込みを止めて停止を報告してください。")
		}
		c.ownerAfter = "absent"
		return nil, nil
	}
	panic("unknown op " + op)
}

func copyObj(m object) object {
	out := make(object, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Synthetic fixtures only. One isolated directory per worker group.
type request struct {
	Op    string
	Args  map[string]string
	Crash string
	Fresh string
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// readRetryDelays: waits before each retry of a read that hit a transient Windows sharing
// conflict (P1-42). Bounded to 20ms in total, like the Python reader (0, 5ms, 15ms).
var readRetryDelays = []time.Duration{5 * time.Millisecond, 15 * time.Millisecond}

// transientShare reports Windows errors that a concurrent replace can cause for a moment:
// ERROR_ACCESS_DENIED (5, e.g. delete pending), ERROR_SHARING_VIOLATION (32), ERROR_LOCK_VIOLATION (33).
func transientShare(err error) bool {
	var code syscall.Errno
	return errors.As(err, &code) && (code == 5 || code == 32 || code == 33)
}

// read only reads, so retrying it never repeats a write. A missing file is still "absent"
// at once; any other error, or a conflict that outlasts the retries, panics as before and
// step() reports it as "io" without touching the records.
func read(name string) []byte {
	for attempt := 0; ; attempt++ {
		b, err := os.ReadFile(name)
		if err == nil {
			return b
		}
		if os.IsNotExist(err) {
			return nil
		}
		if attempt >= len(readRetryDelays) || !transientShare(err) {
			must(err)
		}
		time.Sleep(readRetryDelays[attempt])
	}
}
func point(q request, label string) {
	if q.Crash == label {
		os.Exit(77)
	}
}
func savedJSON(value object) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	must(enc.Encode(value))
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	// Preserve literal backslashes. Only translate unescaped JSON unicode escapes.
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		if b[i] == '\\' && i+1 < len(b) {
			if i+6 <= len(b) && (string(b[i:i+6]) == "\\u2028" || string(b[i:i+6]) == "\\u2029") {
				out = append(out, 0xe2, 0x80, 0xa8+(b[i+5]-'8'))
				i += 6
			} else {
				out = append(out, b[i:i+2]...)
				i += 2
			}
		} else {
			out = append(out, b[i])
			i++
		}
	}
	return out
}
func publish(q request, name string, value object) {
	b, lone := restore(savedJSON(value))
	if lone {
		panic("unencodable record")
	}
	if len(b) > maxBytes {
		panic("preflight length differed")
	}
	f, err := os.CreateTemp(".", "stage-*.tmp")
	must(err)
	defer os.Remove(f.Name())
	defer f.Close()
	if q.Crash == "partial" {
		_, err = f.Write(b[:len(b)/2])
		must(err)
		os.Exit(77)
	}
	_, err = f.Write(b)
	must(err)
	must(f.Sync())
	must(f.Close())
	point(q, "before")
	for i := 1; ; i++ {
		err = os.Rename(f.Name(), name)
		if err == nil {
			break
		}
		if i > 16 || !transientShare(err) {
			break
		}
		wait := i
		if i == 16 {
			wait = 30
		}
		time.Sleep(time.Duration(wait) * time.Millisecond)
	}
	must(err)
	point(q, "after")
}

var lockFile = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func step(q request) (ret object) {
	defer func() {
		if e := recover(); e != nil {
			if _, ok := e.(*os.PathError); ok {
				ret = object{"error": "io", "view": nil}
				return
			}
			if _, ok := e.(*os.LinkError); ok {
				ret = object{"error": "io", "view": nil}
				return
			}
			panic(e)
		}
	}()
	if q.Fresh == "" && q.Op != "view" {
		q.Fresh = randomHex(16)
	}
	required, known := map[string][]string{"acquire": {"agent"}, "release": {"token"}, "acknowledge_pause": {"token", "request_id"}, "confirm_direction": {"token", "request_id"}, "resume": {"request_id", "direction"}, "view": {}, "request_pause": {}}[q.Op]
	if !known || (q.Op != "view" && !recordID.MatchString(q.Fresh)) {
		return object{"error": "usage"}
	}
	for _, k := range required {
		if _, ok := q.Args[k]; !ok {
			return object{"error": "usage"}
		}
	}
	{ // Serialize the snapshot and the update under the same gate.
		f, err := os.OpenFile("gate", os.O_RDWR|os.O_CREATE, 0600)
		must(err)
		defer f.Close()
		// The gate is never renamed or deleted. Only retry acquisition,
		// before reading any records. Cap each wait at 8 ms so a queue of
		// short writers gets more opportunities within 124 ms of sleeps.
		mode := uintptr(3)
		if q.Op == "view" {
			mode = 1
		} // nonblocking shared read
		for attempt := 1; ; attempt++ {
			var ov syscall.Overlapped
			okFlag, _, lockErr := lockFile.Call(f.Fd(), mode, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
			if okFlag != 0 {
				break
			}
			if lockErr != syscall.Errno(33) {
				return object{"error": "io"}
			}
			if attempt > 19 {
				return object{"error": "busy"}
			}
			time.Sleep(time.Duration(min(attempt, 8)) * time.Millisecond)
		}
	}
	c := caseFiles{fresh: q.Fresh, control: read("control.json"), owner: read("owner.json")}
	view, err := c.run(q.Op, q.Args)
	if c.saved != nil {
		publish(q, "control.json", c.saved)
	}
	if c.ownerAfter == "absent" {
		point(q, "before")
		must(os.Remove("owner.json"))
		point(q, "after")
	} else if c.ownerAfter != nil {
		o := c.ownerAfter.(object)
		o["claim_id"] = q.Fresh
		o["since"] = stamp()
		token := randomHex(32)
		o["proof"] = fmt.Sprintf("%x", sha256.Sum256([]byte(token)))
		publish(q, "owner.json", o)
		return object{"error": nil, "view": nil, "token": token}
	}
	if err != nil {
		return object{"error": err.kind, "view": nil}
	}
	return object{"error": nil, "view": view}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, err := rand.Read(b)
	must(err)
	return hex.EncodeToString(b)
}
func main() {
	if string(read("synthetic.marker")) != "p141" {
		panic("fixture required")
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 65536), 1<<20)
	for sc.Scan() {
		var q request
		if !utf8.Valid(sc.Bytes()) || json.Unmarshal(protect(sc.Bytes()), &q) != nil {
			fmt.Println("{\"error\":\"usage\"}")
			continue
		}
		wire, err := json.Marshal(step(q))
		must(err)
		wire, _ = restore(wire)
		_, err = os.Stdout.Write(append(wire, '\n'))
		must(err)
	}
	must(sc.Err())
}
