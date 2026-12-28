package chatrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ErrPending keeps the app's send path closed until it is proven on real apps.
var ErrPending = errors.New("実アプリへの送信は検証待ちです。現在は読取確認のみ利用できます。")

const claudeChat = "https://claude.ai/chat/"

// Config names the two conversations. A check is valid only for the same Config.
type Config struct {
	Native          bool // Use the real apps. Only reading is available.
	ChatGPT, Claude string
}

func (c Config) valid() bool {
	return c.ChatGPT != "" && strings.HasPrefix(c.Claude, claudeChat) && len(c.Claude) > len(claudeChat)
}

func (c Config) peers() ([]Peer, error) {
	if !c.valid() {
		return nil, errors.New("チャット名とClaudeの既存チャットURLを指定してください。")
	}
	if c.Native {
		return []Peer{{"ChatGPT", c.ChatGPT, native{"chatgpt", c.ChatGPT}}, {"Claude", c.Claude, native{"claude", c.Claude}}}, nil
	}
	return []Peer{{"ChatGPT", c.ChatGPT, &demo{name: "ChatGPT", target: c.ChatGPT}}, {"Claude", c.Claude, &demo{name: "Claude", target: c.Claude}}}, nil
}

// Check reads both conversations and sends nothing.
func (c Config) Check(ctx context.Context) error {
	peers, err := c.peers()
	if err != nil {
		return err
	}
	return Check(ctx, peers)
}

// Runner keeps the lock, the stop request and the logs in one folder. The names
// are shared with the earlier Python window, so both never run at once.
type Runner struct{ Data string }

func (r Runner) stopPath() string { return filepath.Join(r.Data, "STOP") }

// Stop asks a running relay to stop before its next step.
func (r Runner) Stop() error {
	for i := 0; ; i++ {
		f, err := os.OpenFile(r.stopPath(), os.O_CREATE|os.O_WRONLY, 0600)
		if err == nil {
			return f.Close()
		}
		// A competing Begin may still hold the previous marker for deletion.
		if i >= 50 || (!errors.Is(err, syscall.Errno(32)) && !errors.Is(err, syscall.ERROR_ACCESS_DENIED)) {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Pin only the marker that predates acquisition. A stop created while
// taking the lock must survive, and a rejected start must remove nothing.
func (r Runner) acquire(take func(string) (*lock, error)) (*lock, error) {
	old, err := open(r.stopPath(), accessDelete, 0, syscall.OPEN_EXISTING, openReparse)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errLock
	}
	if old != nil {
		defer old.Close()
	}
	l, err := take(filepath.Join(r.Data, "RUNNING.lock"))
	if err != nil {
		return nil, err
	}
	if old != nil && !dispose(old) {
		l.release()
		return nil, errLock
	}
	return l, nil
}

func (r Runner) stopped() bool {
	_, err := os.Lstat(r.stopPath())
	return !errors.Is(err, os.ErrNotExist)
}

// Session holds the lock from Begin until Run returns.
type Session struct {
	runner Runner
	peers  []Peer
	topic  string
	rounds int
	lock   *lock
	Log    string
}

// Begin takes the lock and only then clears an earlier stop request.
func (r Runner) Begin(c Config, topic string, rounds int) (*Session, error) {
	if c.Native {
		return nil, ErrPending
	}
	topic = strings.TrimSpace(topic)
	if !validTopic(topic, rounds) {
		return nil, ErrTopic
	}
	peers, err := c.peers()
	if err != nil {
		return nil, err
	}
	logs := filepath.Join(r.Data, "logs")
	if err = os.MkdirAll(logs, 0700); err != nil {
		return nil, errors.New("保存先を用意できません。保存先の権限を確認してください。")
	}
	l, err := r.acquire(takeLock)
	if err != nil {
		return nil, err
	}
	name := strings.Replace(time.Now().Format("20060102-150405.000000"), ".", "-", 1) + ".jsonl"
	return &Session{runner: r, peers: peers, topic: topic, rounds: rounds, lock: l, Log: filepath.Join(logs, name)}, nil
}

// Run relays the simulated conversation and records every step.
func (s *Session) Run(ctx context.Context, report func(string)) error {
	defer s.lock.release()
	r := relay{peers: s.peers, journal: s.write, stopped: s.runner.stopped, report: report,
		timeout: 10 * time.Minute, poll: 100 * time.Millisecond, stable: 200 * time.Millisecond}
	err := r.run(ctx, s.topic, s.rounds)
	if err != nil {
		if e := s.write("stopped", map[string]any{"reason": err.Error()}); e != nil {
			return errors.Join(err, e)
		}
	}
	return err
}

func (s *Session) write(event string, data map[string]any) error {
	data["time"], data["event"] = float64(time.Now().UnixMicro())/1e6, event
	var line bytes.Buffer
	enc := json.NewEncoder(&line)
	enc.SetEscapeHTML(false)
	err := enc.Encode(data)
	if err == nil {
		var f *os.File
		if f, err = os.OpenFile(s.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			_, err = f.Write(line.Bytes())
			err = errors.Join(err, f.Sync(), f.Close())
		}
	}
	if err != nil {
		return errors.New("記録を保存できません。保存先の空きと権限を確認してください。")
	}
	return nil
}
