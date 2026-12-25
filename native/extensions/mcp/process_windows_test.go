package mcp

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Child processes only operate on the synthetic DB created by contractFixture.
type childPipe struct {
	stopBeforeReply bool
	received        int
	signaled        bool
}

func (p *childPipe) Read(b []byte) (int, error) {
	if !p.stopBeforeReply && !p.signaled && p.received > len(handshake) {
		fmt.Println("waiting")
		p.signaled = true
	}
	n, e := os.Stdin.Read(b)
	p.received += n
	return n, e
}
func (childPipe) Close() error { return nil }
func (p *childPipe) Write(b []byte) (int, error) {
	if p.stopBeforeReply && bytes.Contains(b, []byte("structuredContent")) {
		return 0, crashBarrier()
	}
	return os.Stdout.Write(b)
}
func crashBarrier() error {
	fmt.Println("barrier")
	// Parent terminates this isolated process here. EOF is never success.
	_, _ = os.Stdin.Read(make([]byte, 1))
	return ErrOperation
}
func TestMCPPipeChild(t *testing.T) {
	mode := os.Getenv("AI_ORG_TEST_PIPE_MODE")
	if mode == "" {
		t.Skip("child only")
	}
	dir, e := os.Getwd()
	if e != nil || !strings.HasPrefix(filepath.Base(dir), "ai-org-mcp-fixture-") {
		t.Fatal("fixture path")
	}
	if b, err := os.ReadFile("synthetic.marker"); err != nil || string(b) != "temporary-only" {
		t.Fatal("marker")
	}
	db := Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}
	svc := CaseService{DB: db, Cases: filepath.Join(dir, "cases")}
	ctx := context.Background()
	switch mode {
	case "before", "before-confirm":
		err := db.changeJournal(ctx, func(c connection, _ *os.Root) error {
			if mode == "before-confirm" {
				want, _ := (RegisterInput{"test", "example", "", "key"}).receipt("one")
				if _, err := svc.confirmOnce(c, "one", "client", want.ID); err != nil {
					return err
				}
				return crashBarrier()
			}
			if _, err := svc.registerOnce(c, "one", RegisterInput{"test", "example", "", "key"}); err != nil {
				return err
			}
			return crashBarrier()
		})
		t.Fatal(err)
	case "after", "serve":
		q := probeQueue(svc)
		if e := q.ServeOffline(ctx, streamUser, &childPipe{stopBeforeReply: mode == "after"}); e != nil {
			t.Fatal(e)
		}
	default:
		t.Fatal("mode")
	}
}

type pipeProcess struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func startPipe(t *testing.T, dir, mode string) *pipeProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMCPPipeChild$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "AI_ORG_TEST_PIPE_MODE="+mode)
	input, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	output, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	p := &pipeProcess{cmd, input, bufio.NewReader(output)}
	if !strings.HasPrefix(mode, "before") {
		p.send(t, handshake)
		if line := p.line(t); object([]byte(line)).str("id") != "init" {
			t.Fatal(line)
		}
	}
	return p
}
func (p *pipeProcess) send(t *testing.T, raw string) {
	t.Helper()
	if _, e := io.WriteString(p.in, raw); e != nil {
		t.Fatal(e)
	}
}
func (p *pipeProcess) line(t *testing.T) string {
	t.Helper()
	raw, e := p.out.ReadString('\n')
	if e != nil {
		t.Fatal(e, raw)
	}
	return strings.TrimSpace(raw)
}
func (p *pipeProcess) terminate(t *testing.T) {
	t.Helper()
	if line := p.line(t); line != "barrier" {
		t.Fatal(line)
	}
	if e := p.cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	if e := p.cmd.Wait(); e == nil || p.cmd.ProcessState == nil || p.cmd.ProcessState.Success() {
		t.Fatal("expected forced exit")
	}
}
func (p *pipeProcess) finish(t *testing.T) {
	t.Helper()
	if e := p.in.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e := io.Copy(io.Discard, p.out); e != nil {
		t.Fatal(e)
	}
	if e := p.cmd.Wait(); e != nil {
		t.Fatal(e)
	}
}
func assertSnapshot(t *testing.T, db Store, pending, bound int, events int64) {
	t.Helper()
	ctx := context.Background()
	r, e := db.CheckBindings(ctx)
	if e != nil || r.Pending != pending || r.Bound != bound || len(r.Issues) != 0 {
		t.Fatal(r, e)
	}
	if a, e := db.VerifyAudit(ctx); e != nil || a.Events != events {
		t.Fatal(a, e)
	}
}

func TestMCPProcessRecovery(t *testing.T) {
	db := contractFixture(t).Service.DB
	dir := filepath.Dir(db.Path)
	want, _ := (RegisterInput{"test", "example", "", "key"}).receipt("one")
	path := filepath.Join(dir, "inbox", want.ID+".json")
	startPipe(t, dir, "before").terminate(t)
	before, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	assertSnapshot(t, db, 0, 0, 0)
	lost := startPipe(t, dir, "after")
	lost.send(t, callRPC+"\n")
	lost.terminate(t)
	assertSnapshot(t, db, 1, 0, 2)
	if after, e := os.Stat(path); e != nil || !os.SameFile(before, after) {
		t.Fatal("replaced draft", e)
	}
	confirm := fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"confirm_case","arguments":{"project_id":"one","draft_id":"%s"}}}`, want.ID)
	concurrentCalls(t, dir, callRPC, "draft_id", want.ID)
	assertSnapshot(t, db, 1, 0, 10)
	checkConfirmationRestart(t, db, confirm, want.ID)
	concurrentCalls(t, dir, confirm, "case_id", "case-"+want.ID)
	assertSnapshot(t, db, 0, 1, 20)
	checkOutcomes(t, db, "confirm_case:attempt=5,confirm_case:ok=5,register_case:attempt=5,register_case:ok=5")
	entries, e := os.ReadDir(filepath.Join(dir, "cases"))
	if e != nil || len(entries) != 1 || entries[0].Name() != "case-"+want.ID {
		t.Fatal(entries, e)
	}
}
func concurrentCalls(t *testing.T, dir, request, key, want string) {
	t.Helper()
	var workers [4]*pipeProcess
	for i := range workers {
		workers[i] = startPipe(t, dir, "serve")
	}
	// Complete the final byte only after every process has begun reading its request body.
	for _, p := range workers {
		p.send(t, request)
	}
	for _, p := range workers {
		if line := p.line(t); line != "waiting" {
			t.Fatal(line)
		}
	}
	for _, p := range workers {
		p.send(t, "\n")
	}
	for _, p := range workers {
		line := p.line(t)
		result := object(object([]byte(line))["result"])
		if object(result["structuredContent"]).str(key) != want {
			t.Fatal(line)
		}
		p.finish(t)
	}
}
func checkConfirmationRestart(t *testing.T, db Store, confirm, id string) {
	t.Helper()
	dir := filepath.Dir(db.Path)
	startPipe(t, dir, "before-confirm").terminate(t)
	path := filepath.Join(dir, "cases", "case-"+id)
	before, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	r, e := db.CheckBindings(context.Background())
	if e != nil || len(r.Issues) != 1 || r.Issues[0].Draft != id || r.Issues[0].State != "published_unbound" {
		t.Fatal(r, e)
	}
	lost := startPipe(t, dir, "after")
	lost.send(t, confirm+"\n")
	lost.terminate(t)
	assertSnapshot(t, db, 0, 1, 12)
	if after, e := os.Stat(path); e != nil || !os.SameFile(before, after) {
		t.Fatal("replaced case", e)
	}
}
