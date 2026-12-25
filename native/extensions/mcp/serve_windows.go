package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Work runs jobs until the context ends. It is only ever given the worker that
// asks for the owner's approval of every single job.
type Work func(context.Context, ResearchWorker) error

// openApprovals joins the setup to its database, which must exist.
func openApprovals(config string) (Approvals, error) {
	c, err := LoadConfig(config)
	if err != nil {
		return Approvals{}, err
	}
	path := filepath.Join(c.State, "state.sqlite3")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return Approvals{}, fmt.Errorf("MCP の記録がありません：%s", path)
	}
	return NewApprovals(CaseService{DB: Store{Path: path}, Cases: filepath.Join(c.Data, "cases")}, c), nil
}

// ServeRemote runs the server of the outside owner until the context ends.
// Only one server uses a state folder, whether Go or Python.
func ServeRemote(ctx context.Context, config string, work Work) error {
	s, err := openApprovals(config)
	if err != nil {
		return err
	}
	return s.serve(ctx, work, 15*time.Second)
}

func (s Approvals) serve(ctx context.Context, work Work, patience time.Duration) error {
	if work == nil {
		return ErrArguments
	}
	db := &s.Queue.Service.DB
	lock, err := db.lock()
	if err != nil {
		return errors.New("別の MCP サーバーが動いています。")
	}
	working := false
	defer func() {
		if !working {
			lock.Close()
		}
	}()
	db.Held = true
	h, err := s.remote()
	if err != nil {
		return err
	}
	l, err := h.Listen()
	if err != nil {
		return err
	}
	defer l.Close()
	// After the port is ours: nothing can be running any more. A job that was
	// cut off is never sent again, and its case stays claimed for a person to see.
	if _, err = db.reconcile(ctx, "no"); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	// Work that outlasts the patience keeps the lock, else the next server would
	// take it for cut off and start beside it.
	working = true
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer lock.Close()
		keepWorking(ctx, s.Worker(), work, time.Second)
	}()
	err = h.Serve(ctx, l)
	stop()
	select {
	case <-ended:
	case <-time.After(patience):
		err = errors.Join(err, errors.New("実行中の仕事が時間内に終わりませんでした。"))
	}
	return err
}

func (s Approvals) remote() (*Remote, error) {
	var factor *Factor
	if s.Config.Authenticator {
		var err error
		if factor, err = LoadFactor(s); err != nil {
			return nil, err
		}
	}
	verifier, err := s.Config.Verifier()
	if err != nil {
		return nil, err
	}
	return NewRemote(s, factor, verifier.Verify)
}

// keepWorking starts the work again after a failure, so one bad job or a busy
// database does not end it. The failed job itself is not sent again.
func keepWorking(ctx context.Context, w ResearchWorker, work Work, pause time.Duration) {
	for ctx.Err() == nil {
		_ = work(ctx, w)
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// Console lets the person at this PC compare one request and approve it. It
// also works while the server runs. Never dispatch it as an MCP tool.
func Console(ctx context.Context, config string, in io.Reader, out io.Writer) error {
	s, err := openApprovals(config)
	if err != nil {
		return err
	}
	return s.console(ctx, bufio.NewReader(io.LimitReader(in, 4096)), out)
}

func (s Approvals) console(ctx context.Context, in *bufio.Reader, out io.Writer) error {
	fmt.Fprint(out, "ai-org Remote の照合コードを入力（空欄で中止）> ")
	line, err := in.ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	code := strings.ToUpper(strings.TrimSpace(line))
	if code == "" {
		return nil
	}
	r, err := s.Review(ctx, code)
	if err != nil {
		return errors.New("この照合コードの依頼はありません。期限切れか、案件の状態が変わっています。")
	}
	fmt.Fprintln(out, "次の依頼だけを実行します。外部アプリへの送信先、内容、ファイルを確認してください。")
	for _, field := range [][2]string{{"project", r.Project}, {"case_id", r.Args.Case}, {"operation", r.Args.Operation}, {"profile", r.Args.Profile}, {"task", r.Args.Task}, {"request_key", r.Args.Key}} {
		if field[1] != "" {
			fmt.Fprintln(out, field[0], quoted(field[1]))
		}
	}
	fmt.Fprint(out, "許可する場合のみ APPROVE と入力 > ")
	line, err = in.ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	// The whole line, ended with Enter: a cut-off input approves nothing.
	if err == nil && strings.TrimSpace(line) == "APPROVE" {
		job, err := s.Approve(ctx, code, r)
		if err != nil {
			return errors.New("承認できませんでした。依頼の期限か、案件の状態が変わっています。")
		}
		fmt.Fprintln(out, "承認しました：", job.ID)
		return nil
	}
	if err = s.Deny(ctx, code, r); err != nil {
		return err
	}
	fmt.Fprintln(out, "中止しました。")
	return nil
}

// quoted shows a text on one line, with every hidden character spelled out.
func quoted(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	return visible(strings.TrimSuffix(b.String(), "\n"))
}
