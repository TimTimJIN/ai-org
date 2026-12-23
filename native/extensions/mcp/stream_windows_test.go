package mcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

var streamUser = Principal{"one", "client", []string{"cases:write", "cases:read"}}

type inMemory struct {
	*strings.Reader
	strings.Builder
}

func (m *inMemory) Read(b []byte) (int, error)  { return m.Reader.Read(b) }
func (m *inMemory) Close() error                { return nil }
func (m *inMemory) Write(b []byte) (int, error) { return m.Builder.Write(b) }

func transcript(q ResearchQueue, raw string) ([]string, error) {
	m := &inMemory{Reader: strings.NewReader(raw)}
	err := q.ServeOffline(context.Background(), streamUser, m)
	return strings.Split(strings.TrimSuffix(m.Builder.String(), "\n"), "\n"), err
}

const handshake = initRPC + "\r\n" + readyRPC + "\n"

func TestOfflineFrames(t *testing.T) {
	q := contractFixture(t)
	ping := `{"jsonrpc":"2.0","method":"ping","id":1}`
	full := ping + strings.Repeat(" ", rpcLimit-len(ping))
	for _, tail := range []string{callRPC, full + " \n", full + "   " + callRPC + "\n"} {
		replies, err := transcript(q, handshake+tail)
		if err != ErrFrame || len(replies) != 1 {
			t.Fatal("unsafe frame", err, len(replies))
		}
	}
	replies, err := transcript(q, handshake+"{\n"+full+"\r\n"+full+"\n")
	if err != nil || len(replies) != 4 || !strings.Contains(replies[1], "-32700") || replies[2] != replies[3] || object([]byte(replies[2]))["result"] == nil {
		t.Fatal(err, replies)
	}
	if a, e := q.Service.DB.VerifyAudit(context.Background()); e != nil || a.Events != 0 {
		t.Fatal(a, e)
	}
}

func TestOfflineConcurrentReplay(t *testing.T) {
	q := contractFixture(t)
	const n = 6
	start := make(chan struct{})
	ch := make(chan string, n)
	for i := 0; i < n; i++ {
		go func() {
			<-start
			replies, e := transcript(q, handshake+callRPC+"\n")
			if e != nil || len(replies) != 2 {
				ch <- ""
				return
			}
			ch <- replies[1]
		}()
	}
	close(start)
	first := <-ch
	for i := 1; i < n; i++ {
		if v := <-ch; v != first {
			t.Error("inconsistent replay", v)
		}
	}
	if !strings.Contains(first, "draft_id") {
		t.Fatal(first)
	}
	conflict := strings.Replace(callRPC, "example", "other", 1)
	replies, e := transcript(q, handshake+conflict+"\n"+callRPC+"\n")
	if e != nil || len(replies) != 3 || !strings.Contains(replies[1], `"isError":true`) || replies[2] != first {
		t.Fatal(e, replies)
	}
	db := q.Service.DB
	if r, e := db.CheckBindings(context.Background()); e != nil || r.Pending != 1 {
		t.Fatal(r, e)
	}
	checkOutcomes(t, db, "register_case:attempt=8,register_case:failed=1,register_case:ok=7")
}

// Signal when the response is ready but no bytes have reached the caller.
type blockedReply struct {
	net.Conn
	writing chan struct{}
}

func (b *blockedReply) Write(raw []byte) (int, error) {
	if strings.Contains(string(raw), "draft_id") {
		close(b.writing)
	}
	return b.Conn.Write(raw)
}

func TestOfflineDisconnect(t *testing.T) {
	q := contractFixture(t)
	for _, commit := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		client, server := net.Pipe()
		defer client.Close()
		defer cancel()
		deadline, _ := ctx.Deadline()
		client.SetDeadline(deadline)
		done := make(chan error, 1)
		conn := &blockedReply{server, make(chan struct{})}
		go func() { done <- q.ServeOffline(ctx, streamUser, conn) }()
		if _, e := io.WriteString(client, handshake); e != nil {
			t.Fatal(e)
		}
		if _, e := bufio.NewReader(client).ReadString('\n'); e != nil {
			t.Fatal(e)
		}
		if commit {
			if _, e := io.WriteString(client, callRPC+"\n"); e != nil {
				t.Fatal(e)
			}
			select {
			case <-conn.writing:
			case <-ctx.Done():
				t.Fatal("no reply")
			}
		} else {
			if _, e := io.WriteString(client, callRPC); e != nil {
				t.Fatal(e)
			}
		}
		cancel()
		select {
		case e := <-done:
			if !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("stream still blocked")
		}
		count := 0
		if commit {
			count = 1
		}
		if r, e := q.Service.DB.CheckBindings(context.Background()); e != nil || r.Pending != count {
			t.Fatal(r, e)
		}
	}
	replies, e := transcript(q, callRPC+"\n"+handshake+callRPC+"\n")
	if e != nil || len(replies) != 3 || !strings.Contains(replies[0], "-32002") || !strings.Contains(replies[2], "draft_id") {
		t.Fatal(e, replies)
	}
	if r, e := q.Service.DB.CheckBindings(context.Background()); e != nil || r.Pending != 1 {
		t.Fatal(r, e)
	}
	checkOutcomes(t, q.Service.DB, "register_case:attempt=2,register_case:ok=2")
}
func TestOfflineCancelQueued(t *testing.T) {
	q := contractFixture(t)
	s := q.OfflineSession(streamUser)
	checkRPC(t, s, initRPC, 0)
	checkRPC(t, s, readyRPC, 1)
	s.gate <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan []byte, 1)
	go func() { close(started); done <- s.Handle(ctx, []byte(callRPC)) }()
	<-started
	cancel()
	select {
	case r := <-done:
		if !strings.Contains(string(r), "-32603") || string(object(r)["id"]) != "9007199254740993" {
			t.Fatal(string(r))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation blocked behind active request")
	}
	<-s.gate
	if a, e := q.Service.DB.VerifyAudit(context.Background()); e != nil || a.Events != 0 {
		t.Fatal(a, e)
	}
	checkRPC(t, s, callRPC, 0)
}
