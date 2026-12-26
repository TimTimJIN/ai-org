package mcp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// written puts the setup of a fixture into a file, on a free port.
func (f remoteFixture) written() (string, string) {
	f.t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		f.t.Fatal(err)
	}
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	state := encode(filepath.Dir(f.Queue.Service.DB.Path))
	text := strings.NewReplacer(`"project":{`, `"one":{`, `"project":"project"`, `"project":"one"`, `"alpha"`, `"client"`, `"C:\\state"`, state, "8766", port).Replace(configText(filepath.Dir(f.Queue.Service.Cases)))
	path := filepath.Join(f.t.TempDir(), "config.json")
	if err = os.WriteFile(path, []byte(text), 0600); err != nil {
		f.t.Fatal(err)
	}
	return path, "http://127.0.0.1:" + port
}

func TestServeRemote(t *testing.T) {
	f := newRemote(t)
	path, url := f.written()
	first := f.approve(f.propose(f.ask).Code, f.review(f.propose(f.ask).Code))
	f.change("UPDATE jobs SET status='running'")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	begun, done := make(chan ResearchWorker, 1), make(chan error, 1)
	go func() {
		done <- ServeRemote(ctx, path, func(ctx context.Context, w ResearchWorker) error {
			begun <- w
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	var w ResearchWorker
	select {
	case w = <-begun:
	case err := <-done:
		t.Fatal(err)
	}
	if w.Owner == nil || !w.Queue.Service.DB.Held || len(w.Clients) != 1 {
		t.Error("the worker does not ask for approval", w)
	}
	f.holds("cut off, not sent again", "(SELECT status FROM jobs WHERE id='"+first+"')='interrupted'")
	// The worker of the server passes its own lock, and nobody else does.
	if _, err := w.ClaimNext(ctx); err != ErrUnavailable {
		t.Error(err)
	}
	if err := ServeRemote(ctx, path, func(context.Context, ResearchWorker) error { return nil }); err == nil || !strings.Contains(err.Error(), "別の MCP サーバー") {
		t.Error("a second server", err)
	}
	r, err := (&http.Client{Timeout: 10 * time.Second}).Get(url + metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	if r.Body.Close(); r.StatusCode != 200 {
		t.Error(r.StatusCode)
	}
	stop()
	if err = <-done; err != nil {
		t.Error(err)
	}
	f.unlocked()
}

// unlocked waits until the server has let go.
func (f remoteFixture) unlocked() {
	f.t.Helper()
	for range 200 {
		if lock, err := f.Queue.Service.DB.lock(); err == nil {
			lock.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("still locked")
}

// Work that does not stop in time keeps the next server out until it has.
func TestServePatience(t *testing.T) {
	f := newRemote(t)
	path, _ := f.written()
	s, err := openApprovals(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	release := make(chan struct{})
	err = s.serve(ctx, func(context.Context, ResearchWorker) error {
		stop()
		<-release
		return nil
	}, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "時間内に終わりませんでした") {
		t.Error(err)
	}
	if lock, err := f.Queue.Service.DB.lock(); err == nil {
		lock.Close()
		t.Error("let go of the lock while the work runs")
	}
	close(release)
	f.unlocked()
}

// Without the authenticator there is no key to miss.
func TestServeLocalOnly(t *testing.T) {
	f := newRemote(t)
	path, _ := f.written()
	raw, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path, []byte(strings.Replace(string(raw), `"authenticator":true`, `"authenticator":false`, 1)), 0600)
	}
	if err = errors.Join(err, os.Remove(filepath.Join(filepath.Dir(f.Queue.Service.DB.Path), factorKey))); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	if err = ServeRemote(ctx, path, func(context.Context, ResearchWorker) error { stop(); return nil }); err != nil {
		t.Error(err)
	}
	f.unlocked()
}

func TestServeRefuses(t *testing.T) {
	f := newRemote(t)
	path, url := f.written()
	never := func(context.Context, ResearchWorker) error { t.Error("worked"); return nil }
	refuse := func(why string, work Work) {
		t.Helper()
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := ServeRemote(ctx, path, work); err == nil || ctx.Err() != nil {
			t.Error(why, err)
		}
	}
	refuse("no worker", nil)
	f.change("INSERT INTO jobs(id,project,case_id,profile,status) VALUES('" + strings.Repeat("a", 32) + "','one','" + f.ask.Case + "','pc:excel','running')")
	l, err := net.Listen("tcp4", strings.TrimPrefix(url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	refuse("port in use", never)
	f.holds("left alone without the port", "(SELECT status FROM jobs)='running'")
	l.Close()
	dir := filepath.Dir(f.Queue.Service.DB.Path)
	marker := filepath.Join(dir, "terminal-"+strings.Repeat("a", 32)+".json")
	if err = os.WriteFile(marker, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	// All or nothing: the good end of another job waits as well.
	f.change("INSERT INTO jobs(id,project,case_id,profile,status) VALUES('" + strings.Repeat("0", 32) + "','one','" + f.ask.Case + "','claude','running')")
	refuse("broken end of a job", never)
	f.holds("nothing changed", "(SELECT count(*) FROM jobs WHERE status='running')=2")
	if err = errors.Join(os.Remove(marker), os.Rename(filepath.Join(dir, factorKey), filepath.Join(dir, "away"))); err != nil {
		t.Fatal(err)
	}
	refuse("no key", never)
	if err = errors.Join(os.Rename(filepath.Join(dir, "away"), filepath.Join(dir, factorKey)), os.Rename(f.Queue.Service.DB.Path, f.Queue.Service.DB.Path+"x")); err != nil {
		t.Fatal(err)
	}
	refuse("no database", never)
	if _, err = os.Lstat(f.Queue.Service.DB.Path); err == nil {
		t.Error("made a database")
	}
	path += "x"
	refuse("no setup", never)
}

func TestKeepWorking(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	n := 0
	keepWorking(ctx, ResearchWorker{}, func(context.Context, ResearchWorker) error {
		if n++; n == 3 {
			stop()
		}
		return ErrStorage
	}, time.Millisecond)
	if n != 3 {
		t.Error(n)
	}
}

func TestConsole(t *testing.T) {
	f := newRemote(t)
	path, _ := f.written()
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Config = c
	say := func(in string) (string, error) {
		var out strings.Builder
		err := Console(context.Background(), path, strings.NewReader(in), &out)
		return out.String(), err
	}
	for _, in := range []string{"", "\n", "  \r\n"} {
		if out, err := say(in); err != nil || strings.Contains(out, "APPROVE") {
			t.Error(out, err)
		}
	}
	if out, err := say("0123456789AB\nAPPROVE\n"); err == nil || strings.Contains(out, "APPROVE") {
		t.Error("unknown code", out)
	}
	f.ask.Task = "[[\"a<b\\n\u202e\"]]"
	code := f.propose(f.ask).Code
	out, err := say(strings.ToLower(code) + "\r\nAPPROVE\r\n")
	if err != nil || !strings.Contains(out, "承認しました") || !strings.Contains(out, "task \"[[\\\"a<b\\\\n'\\u202e'\\\"]]\"\n") || !strings.Contains(out, "operation \"excel\"\n") || strings.Contains(out, "profile") {
		t.Error(out, err)
	}
	f.holds("queued", "(SELECT count(*) FROM jobs WHERE status='queued')=1")
	f.holds("by the person here", "EXISTS(SELECT 1 FROM audit WHERE actor='local-operator' AND action='pc.approve_one' AND outcome='ok')")
	f.change("UPDATE jobs SET status='completed'")
	for i, answer := range []string{"approve\n", "\n", "APPROVE", "APPROVE it\n", ""} {
		f.ask.Key = "no" + strconv.Itoa(i)
		if out, err = say(f.propose(f.ask).Code + "\n" + answer); err != nil || !strings.HasSuffix(out, "中止しました。\n") {
			t.Error(answer, out, err)
		}
	}
	f.holds("nothing more", "(SELECT count(*) FROM jobs)=1 AND NOT EXISTS(SELECT 1 FROM oauth WHERE kind='pc_pending')")
}

// A setup that names no usable owner makes no server.
func TestRemoteRefusesOwner(t *testing.T) {
	f := newRemote(t)
	path, _ := f.written()
	s, err := openApprovals(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.remote(); err != nil {
		t.Fatal(err)
	}
	s.Config.Owner.Domain = ""
	if r, err := s.remote(); err == nil || r != nil {
		t.Error("a server without an owner", err)
	}
}

// The person at the window never reads that something was done when it was not.
func TestConsoleFailures(t *testing.T) {
	f := newRemote(t)
	path, _ := f.written()
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Config = c
	say := func(answer string) (string, error) {
		var out strings.Builder
		err := Console(context.Background(), path, strings.NewReader(f.propose(f.ask).Code+"\n"+answer+"\n"), &out)
		return out.String(), err
	}
	f.change("CREATE TRIGGER fail BEFORE INSERT ON audit WHEN NEW.actor='local-operator' BEGIN SELECT RAISE(ABORT,'fail'); END")
	for _, answer := range []string{"APPROVE", "no"} {
		out, err := say(answer)
		if err == nil || !strings.Contains(out, "APPROVE と入力") || strings.Contains(out, "承認しました") || strings.Contains(out, "中止しました") {
			t.Error(answer, out, err)
		}
		if approving := answer == "APPROVE"; approving != (err != nil && strings.Contains(err.Error(), "承認できませんでした")) {
			t.Error(answer, err)
		}
		f.holds("nothing started, the request still waits", "NOT EXISTS(SELECT 1 FROM jobs) AND EXISTS(SELECT 1 FROM oauth WHERE kind='pc_pending')")
	}
}
