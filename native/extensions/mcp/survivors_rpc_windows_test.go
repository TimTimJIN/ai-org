package mcp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

const pingRPC = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

func TestSurvivorRPCMessage(t *testing.T) {
	s := contractFixture(t).OfflineSession(streamUser)
	full := pingRPC + strings.Repeat(" ", rpcLimit-len(pingRPC))
	checkRPC(t, s, full, 0)
	checkRPC(t, s, full+" ", -32700)
	checkRPC(t, s, strings.Replace(pingRPC, "ping", "\xff", 1), -32700)
	checkRPC(t, s, strings.Replace(pingRPC, "2.0", "1.0", 1), -32600)
	checkRPC(t, s, `{"id":1,"method":"ping"}`, -32600)
	checkRPC(t, s, strings.Replace(pingRPC, "ping", "", 1), -32600)
	checkRPC(t, s, `{"jsonrpc":"2.0","id":1}`, -32600)
}

func TestSurvivorRPCParams(t *testing.T) {
	q := contractFixture(t)
	with := func(method, params string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
	}
	s := q.OfflineSession(streamUser)
	for _, bad := range []string{`{}`, `{"protocolVersion":"x","capabilities":{},"clientInfo":{"name":"a"}}`, `{"protocolVersion":"x","capabilities":{},"clientInfo":{"version":"1"}}`,
		`{"protocolVersion":"x","clientInfo":{"name":"a","version":"1"}}`, `{"capabilities":{},"clientInfo":{"name":"a","version":"1"}}`,
		`{"protocolVersion":"x","capabilities":{},"clientInfo":{"name":"a","version":"1"},"_meta":1}`} {
		checkRPC(t, s, with("initialize", bad), -32602)
	}
	checkRPC(t, s, with("initialize", `{"protocolVersion":"x","capabilities":{},"clientInfo":{"name":"a","version":"1"},"_meta":{}}`), 0)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	// Only the right notification, with nothing unexpected, ends the handshake.
	for _, other := range []string{strings.Replace(readyRPC, "initialized", "other", 1), strings.TrimSuffix(readyRPC, "}") + `,"params":{"x":1}}`} {
		checkRPC(t, s, other, 1)
		checkRPC(t, s, list, -32002)
	}
	checkRPC(t, s, readyRPC, 1)
	for _, method := range []string{"ping", "tools/list"} {
		for params, code := range map[string]int{`{}`: 0, `{"_meta":{}}`: 0, `{"_meta":1}`: -32602, `{"x":1}`: -32602, `[]`: -32602} {
			checkRPC(t, s, with(method, params), code)
		}
	}
	meta := func(v string) string { return strings.Replace(callRPC, `"name":`, `"_meta":`+v+`,"name":`, 1) }
	checkRPC(t, s, meta("1"), -32602)
	assertSnapshot(t, q.Service.DB, 0, 0, 0)
	checkRPC(t, s, meta("{}"), 0)
}

func TestSurvivorRPCStopped(t *testing.T) {
	var none OfflineSession // Not made by OfflineSession: refuses, never runs.
	checkRPC(t, &none, pingRPC, -32603)
	checkRPC(t, &none, readyRPC, 1)

	q := contractFixture(t)
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	s := q.OfflineSession(streamUser)
	checkRPC(t, s, initRPC, 0)
	for range 64 { // The free place and the ended context are chosen between at random.
		if !strings.Contains(string(s.Handle(ended, []byte(pingRPC))), "-32603") {
			t.Fatal("answered after the end")
		}
		if s.Handle(ended, []byte(readyRPC)) != nil || s.phase != 1 {
			t.Fatal("went on after the end")
		}
	}
	s.gate <- struct{}{}
	if b := s.Handle(ended, []byte(readyRPC)); b != nil {
		t.Error("answered a notification", string(b))
	}
}

func TestSurvivorRejectionClock(t *testing.T) {
	q := contractFixture(t)
	h := testHandler(t, q)
	now := time.Unix(100_000, 0)
	h.now = func() time.Time { return now }
	for _, step := range []time.Duration{0, 59 * time.Second, -time.Hour, time.Second} {
		now = now.Add(step)
		if err := h.sampleRejection(t.Context(), 404); err != nil {
			t.Fatal(err)
		}
	}
	// A clock that was set back does not silence the record.
	checkOutcomes(t, q.Service.DB, "http.reject:404=2")
}

type scriptedStream struct {
	io.Reader
	short  bool
	fail   error
	writes int
}

func (s *scriptedStream) Write(p []byte) (int, error) {
	s.writes++
	if s.short || s.fail != nil {
		return 1, s.fail
	}
	return len(p), nil
}
func (*scriptedStream) Close() error { return nil }

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestSurvivorStream(t *testing.T) {
	q := contractFixture(t)
	broken := errors.New("broken")
	two := func() io.Reader { return bytes.NewReader([]byte(pingRPC + "\n" + pingRPC + "\n")) }
	for name, c := range map[string]struct {
		s      *scriptedStream
		want   error
		writes int
	}{
		"good":  {&scriptedStream{Reader: two()}, nil, 2},
		"write": {&scriptedStream{Reader: two(), fail: broken}, broken, 1},
		"short": {&scriptedStream{Reader: two(), short: true}, io.ErrShortWrite, 1},
		"read":  {&scriptedStream{Reader: failingReader{broken}}, broken, 0},
	} {
		if err := q.ServeOffline(t.Context(), streamUser, c.s); err != c.want || c.s.writes != c.writes {
			t.Error(name, err, c.s.writes)
		}
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	s := &scriptedStream{}
	if err := writeReply(ended, s, []byte("x")); err != context.Canceled || s.writes != 0 {
		t.Error("wrote after the end", err, s.writes)
	}
}
