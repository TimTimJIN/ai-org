package progress

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"
)

type Call struct {
	ID, Session, Agent                   string
	At                                   time.Time
	Input, CacheRead, CacheWrite, Output int64
}

func merge(a, b Call) Call {
	if b.At.Before(a.At) || b.At.Equal(a.At) && b.Session < a.Session {
		a.At, a.Session = b.At, b.Session
	}
	a.Input = max(a.Input, b.Input)
	a.CacheRead = max(a.CacheRead, b.CacheRead)
	a.CacheWrite = max(a.CacheWrite, b.CacheWrite)
	a.Output = max(a.Output, b.Output)
	return a
}

const maxLine = 64 << 20

func lines(r io.Reader, accept func(record) bool) (int, error) {
	fail := errors.New("記録を読み取れません")
	if r == nil {
		return 0, fail
	}
	br := bufio.NewReader(r)
	var line []byte
	skipped := 0
	tooLong := false
	for {
		part, err := br.ReadSlice('\n')
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			return skipped, fail
		}
		part = bytes.TrimSuffix(part, []byte("\n"))
		// Allow a trailing CR in Windows line endings.
		if len(line)+len(part) > maxLine+1 {
			tooLong = true
		}
		if !tooLong {
			line = append(line, part...)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if tooLong || len(line) > maxLine {
			skipped++
		} else if len(bytes.TrimSpace(line)) != 0 {
			var obj record
			if json.Unmarshal(line, &obj) != nil || obj.str("type") == "" || !accept(obj) {
				skipped++
			}
		}
		if err == io.EOF {
			return skipped, nil
		}
		line = line[:0]
		tooLong = false
	}
}

type record map[string]json.RawMessage

func (o record) str(k string) string {
	var s string
	json.Unmarshal(o[k], &s)
	return s
}
func (o record) obj(k string) record {
	var v record
	json.Unmarshal(o[k], &v)
	return v
}
func (o record) count(k string) int64 {
	n, err := strconv.ParseInt(string(o[k]), 10, 64)
	if err != nil {
		return -1
	}
	return n
}
func (o record) at() time.Time {
	t, _ := time.Parse(time.RFC3339, o.str("timestamp"))
	return t
}

func ReadClaude(r io.Reader) (calls []Call, skipped int, err error) {
	seen := map[string]int{}
	skipped, err = lines(r, func(o record) bool {
		if o.str("type") != "assistant" {
			return true
		}
		m := o.obj("message")
		if m.str("model") == "<synthetic>" {
			return true
		}
		u := m.obj("usage")
		c := Call{m.str("id"), o.str("sessionId"), "claude", o.at(), u.count("input_tokens"), u.count("cache_read_input_tokens"), u.count("cache_creation_input_tokens"), u.count("output_tokens")}
		if !valid(c) {
			return false
		}
		if i, ok := seen[c.ID]; ok {
			calls[i] = merge(calls[i], c)
		} else {
			seen[c.ID] = len(calls)
			calls = append(calls, c)
		}
		return true
	})
	return
}

type counters struct{ input, read, write, output int64 }

func (n counters) delta(p counters) counters {
	if n.input < p.input || n.read < p.read || n.write < p.write || n.output < p.output {
		return n
	}
	return counters{n.input - p.input, n.read - p.read, n.write - p.write, n.output - p.output}
}

// point is one report of a Codex session: its running total and its last call.
type point struct {
	session     string
	at          time.Time
	total, last counters
}

func (n counters) valid() bool {
	return min(n.input, n.read, n.write, n.output) >= 0 && n.input-n.read >= n.write
}

func usage(u record) counters {
	n := counters{u.count("input_tokens"), u.count("cached_input_tokens"), 0, u.count("output_tokens")}
	if _, ok := u["cache_write_input_tokens"]; ok {
		n.write = u.count("cache_write_input_tokens")
	}
	return n
}

func readPoints(r io.Reader) (points []point, skipped int, err error) {
	var session string
	skipped, err = lines(r, func(o record) bool {
		switch o.str("type") {
		case "session_meta":
			if session == "" {
				session = o.obj("payload").str("id")
			}
			return session != ""
		case "event_msg":
		default:
			return true
		}
		p := o.obj("payload")
		if p.str("type") == "" {
			return false
		}
		if p.str("type") != "token_count" || string(p["info"]) == "null" {
			return true
		}
		info := p.obj("info")
		x := point{session, o.at(), usage(info.obj("total_token_usage")), counters{}}
		if session == "" || x.at.IsZero() || !x.total.valid() {
			return false
		}
		if _, ok := info["last_token_usage"]; ok {
			x.last = usage(info.obj("last_token_usage"))
		}
		points = append(points, x)
		return true
	})
	return
}

// first is the use of a call without a known total before it. A continued
// session starts from the total of its earlier file, so its last call counts.
func (x point) first() counters {
	if l := x.last; l != (counters{}) && l.valid() && l.input <= x.total.input && l.read <= x.total.read && l.write <= x.total.write && l.output <= x.total.output {
		return l
	}
	return x.total
}

// codexCalls takes the differences in the order of time, over all files of a
// session. A total seen before is a repeat or a copy and adds nothing.
func codexCalls(points []point) (calls []Call, skipped int) {
	type progress struct {
		prev counters
		seen map[counters]bool
		n    int
	}
	sessions := map[string]*progress{}
	points = slices.Clone(points)
	slices.SortStableFunc(points, func(a, b point) int { return a.at.Compare(b.at) })
	for _, x := range points {
		s := sessions[x.session]
		if s == nil {
			s = &progress{seen: map[counters]bool{{}: true}}
			sessions[x.session] = s
		}
		if s.seen[x.total] {
			continue
		}
		d := x.total.delta(s.prev)
		if d == x.total { // The first report, or a total that began again.
			d = x.first()
		}
		if !d.valid() {
			skipped++
			continue
		}
		s.n++
		calls = append(calls, Call{x.session + "#" + strconv.Itoa(s.n), x.session, "codex", x.at, d.input - d.read - d.write, d.read, d.write, d.output})
		s.prev, s.seen[x.total] = x.total, true
	}
	return
}

func ReadCodex(r io.Reader) ([]Call, int, error) {
	points, skipped, err := readPoints(r)
	calls, bad := codexCalls(points)
	return calls, skipped + bad, err
}
