package allocate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxLine   = 1024 * 1024
	maxWindow = 365 * 24 * 60 // minutes
	// The years RFC 3339 can write, 0000 to 9999.
	firstUnix = -62167219200
	lastUnix  = 253402300799
)

// pick reads the named members of an object and skips the others.
// repeated holds the names seen more than once, ignoring case.
// found is nil when raw is not an object. The caller has checked JSON syntax.
func pick(raw []byte, names ...string) (found map[string]json.RawMessage, repeated map[string]bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, _ := d.Token(); tok != json.Delim('{') {
		return nil, nil
	}
	found, repeated = map[string]json.RawMessage{}, map[string]bool{}
	seen := map[string]bool{}
	for d.More() {
		tok, _ := d.Token()
		key, ok := tok.(string)
		var value json.RawMessage
		if !ok || d.Decode(&value) != nil {
			return nil, nil
		}
		for _, name := range names {
			if !strings.EqualFold(key, name) {
				continue
			}
			if seen[name] {
				repeated[name] = true
			}
			seen[name] = true
			if key == name {
				found[name] = value
			}
		}
	}
	return found, repeated
}

func absent(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// percent rounds up exactly, so the remaining share is never overstated.
func percent(raw json.RawMessage) (int, bool) {
	number, negative := strings.CutPrefix(string(raw), "-")
	if number == "" || number[0] < '0' || number[0] > '9' {
		return 0, false
	}
	mantissa, power, scaled := strings.Cut(strings.ToLower(number), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	// The value is 0.<digits> times ten to the point.
	point := int64(len(digits) - len(fraction))
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		return 0, true
	}
	if scaled {
		// Out of range gives the nearest limit, far beyond any line length.
		e, _ := strconv.ParseInt(power, 10, 64)
		point += min(max(e, -1<<40), 1<<40)
	}
	if negative || point > 3 {
		return 0, false
	}
	if point <= 0 {
		return 1, true
	}
	n := 0
	for i := range int(point) {
		n *= 10
		if i < len(digits) {
			n += int(digits[i] - '0')
		}
	}
	if len(digits) > int(point) {
		n++
	}
	return n, n <= 100
}

// ReadCodex takes the usage records out of one log line. It reports false for
// lines without them. Errors never quote the input.
func ReadCodex(line []byte, agent string) ([]Usage, bool, error) {
	if len(line) > maxLine || !utf8.Valid(line) || !json.Valid(line) {
		return nil, false, fmt.Errorf("1MB 以内の UTF-8 JSON が必要です")
	}
	top, topTwice := pick(line, "timestamp", "type", "payload")
	if topTwice["payload"] {
		return nil, false, fmt.Errorf("payload が重複しています")
	}
	payload, payloadTwice := pick(top["payload"], "type", "rate_limits")
	if absent(payload["rate_limits"]) && !payloadTwice["rate_limits"] {
		return nil, false, nil
	}
	if len(topTwice)+len(payloadTwice) > 0 {
		return nil, false, fmt.Errorf("読み取る項目が重複しています")
	}
	if text(top["type"]) != "event_msg" || text(payload["type"]) != "token_count" {
		return nil, false, nil
	}
	limits, limitsTwice := pick(payload["rate_limits"], "limit_id", "primary", "secondary")
	if limits == nil || len(limitsTwice) > 0 {
		return nil, false, fmt.Errorf("rate_limits の形が不正か、項目が重複しています")
	}
	// Other limits, such as those of one model, must not replace the main one.
	if !absent(limits["limit_id"]) && text(limits["limit_id"]) != "codex" {
		return nil, false, nil
	}
	var rows []Usage
	for _, name := range []string{"primary", "secondary"} {
		if absent(limits[name]) {
			continue
		}
		u, err := readWindow(limits[name])
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", name, err)
		}
		// The parser's own error would quote the value.
		if u.ReadAt, err = parseTime(text(top["timestamp"])); err != nil {
			return nil, false, fmt.Errorf("timestamp は RFC 3339 形式が必要です")
		}
		if !u.ResetsAt.After(u.ReadAt) {
			return nil, false, fmt.Errorf("%s: resets_at は timestamp より後が必要です", name)
		}
		u.Agent = agent
		rows = append(rows, u)
	}
	return rows, len(rows) > 0, nil
}

func readWindow(raw json.RawMessage) (Usage, error) {
	m, repeated := pick(raw, "used_percent", "window_minutes", "resets_at")
	if m == nil || len(repeated) > 0 {
		return Usage{}, fmt.Errorf("枠の形が不正か、項目が重複しています")
	}
	used, ok := percent(m["used_percent"])
	if !ok {
		return Usage{}, fmt.Errorf("used_percent は0〜100の数が必要です")
	}
	minutes, err := strconv.ParseInt(string(m["window_minutes"]), 10, 64)
	if err != nil || minutes < 1 || minutes > maxWindow {
		return Usage{}, fmt.Errorf("window_minutes は1分以上1年以下の整数が必要です")
	}
	reset, err := strconv.ParseInt(string(m["resets_at"]), 10, 64)
	if err != nil || reset < firstUnix || reset > lastUnix {
		return Usage{}, fmt.Errorf("resets_at は Unix 秒の整数が必要です")
	}
	window := fmt.Sprintf("%dm", minutes)
	switch minutes {
	case 300:
		window = "5h"
	case 10080:
		window = "week"
	}
	return Usage{Window: window, UsedPercent: used, ResetsAt: time.Unix(reset, 0).UTC()}, nil
}

// Latest keeps the newest record of each agent and window, in that order.
// At the same time the higher use wins, then the later reset, so the input
// order never matters.
func Latest(rows []Usage) []Usage {
	out := append([]Usage{}, rows...)
	slices.SortStableFunc(out, func(x, y Usage) int {
		if n := strings.Compare(x.Agent, y.Agent); n != 0 {
			return n
		}
		if n := strings.Compare(x.Window, y.Window); n != 0 {
			return n
		}
		if n := y.ReadAt.Compare(x.ReadAt); n != 0 {
			return n
		}
		if x.UsedPercent != y.UsedPercent {
			if x.UsedPercent > y.UsedPercent {
				return -1
			}
			return 1
		}
		return y.ResetsAt.Compare(x.ResetsAt)
	})
	return slices.CompactFunc(out, func(x, y Usage) bool {
		return x.Agent == y.Agent && x.Window == y.Window
	})
}

// Merge lays rows over the usage of c. Parse checks the result and gives it
// memory of its own.
func Merge(c Config, rows []Usage) (Config, error) {
	ids := map[string]bool{}
	for i, a := range c.Agents {
		// JSON encoding would silently replace invalid bytes.
		if !utf8.ValidString(a.Name) {
			return Config{}, fmt.Errorf("agents[%d] の名前が UTF-8 ではありません", i)
		}
		ids[a.ID] = true
	}
	for i, u := range rows {
		if !ids[u.Agent] {
			return Config{}, fmt.Errorf("追加する記録[%d] の担当者が agents にありません", i)
		}
	}
	c.Usage = Latest(slices.Concat(c.Usage, rows))
	for i, u := range c.Usage {
		if !utf8.ValidString(u.Window) {
			return Config{}, fmt.Errorf("usage[%d] の枠の名前が UTF-8 ではありません", i)
		}
	}
	var raw bytes.Buffer
	e := json.NewEncoder(&raw)
	e.SetEscapeHTML(false)
	if e.Encode(c) != nil {
		return Config{}, fmt.Errorf("設定を JSON にできません")
	}
	merged, err := Parse(bytes.TrimSpace(raw.Bytes()))
	if err != nil {
		return Config{}, fmt.Errorf("重ねた結果が不正です: %w", err)
	}
	return merged, nil
}
