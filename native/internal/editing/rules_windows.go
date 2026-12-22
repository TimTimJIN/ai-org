//go:build windows

package editing

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/policy"
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const maxBytes = casestore.MaxBytes

var recordID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type failure struct{ kind, message string }

func (f *failure) Error() string {
	if f.message == "" {
		return f.kind
	}
	return f.message
}
func valueErr(m string) *failure { return &failure{"value", m} }

type object = map[string]any

// ---- Python-compatible primitives -------------------------------------------------------

// isSpace mirrors str.isspace() for str.strip(): Go's unicode.IsSpace lacks U+001C..U+001F.
func isSpace(r rune) bool {
	switch {
	case r >= 0x1c && r <= 0x1f:
		return true
	case r == ' ', r >= '\t' && r <= '\r', r == 0x85, r == 0xa0, r == 0x1680,
		r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

func strip(s string) string { return strings.TrimFunc(s, isSpace) }

func textLength(s string) int {
	return utf8.RuneCountInString(s) - strings.Count(s, "\x00z") - 5*strings.Count(s, "\x00s")
}

// decodeRecord mirrors json.loads(bytes.decode("utf-8")): UTF-8 errors and a BOM are separate kinds.
func decodeRecord(raw []byte) (any, *failure) {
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

func stamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00") }

type caseFiles struct {
	fresh                          string
	encoded                        []byte
	control, owner                 []byte // nil = absent
	saved                          object // control written by this operation
	newAgent                       string
	controlTooLarge, ownerTooLarge bool
}

func str(m object, key string) (string, bool) { s, ok := m[key].(string); return s, ok }

func (c *caseFiles) current() (object, *failure) {
	if c.ownerTooLarge {
		return nil, valueErr("ファイルが200KBを超えています。")
	}
	if c.owner == nil {
		return nil, nil
	}

	v, err := decodeRecord(c.owner)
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
	if c.controlTooLarge {
		return nil, valueErr("ファイルが200KBを超えています。")
	}
	if c.control == nil {
		return object{"state": "active", "direction": ""}, nil
	}
	if len(c.control) > maxBytes {
		return nil, valueErr("ファイルが200KBを超えています。")
	}
	v, err := decodeRecord(c.control)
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
	encoded, err := savedJSON(state)
	if err != nil {
		return err
	}
	encoded, lone := restore(encoded)
	if lone {
		return &failure{"unicode", ""}
	}
	if len(encoded) > maxBytes {
		return valueErr("保存する記録が200KBを超えています。内容を分けてください。")
	}
	c.saved = state
	c.encoded = encoded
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
	if token == "" || owner == nil || subtle.ConstantTimeCompare([]byte(owner["proof"].(string)), []byte(proof)) != 1 {
		return nil, valueErr("この作業の編集権を確認できません。")
	}
	return owner, nil
}

func (c *caseFiles) run(op string, args map[string]string) (object, *failure) {
	switch op {
	case "view":
		return c.controlView()
	case "acquire":
		agent := args["agent"]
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
		if !policy.CanAcquire(state["state"] == "active", owner != nil) {
			return nil, valueErr(fmt.Sprintf("編集権は %s が保持しています。", owner["agent"]))
		}
		c.newAgent = agent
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
		direction := args["direction"]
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

		return nil, nil
	}
	return nil, valueErr("未対応の操作です。")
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

func savedJSON(value object) ([]byte, *failure) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		return nil, valueErr("記録の変換に失敗しました。")
	}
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
	return out, nil
}
