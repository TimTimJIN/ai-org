package main

import (
	"ai-org/native/internal/allocate"
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// codexUsage takes the last usage record out of the newest logs of the Codex CLI.
// Nothing else in them is kept or shown. No model is called, so the record can
// be old: the caller judges its age.
func codexUsage(home, agent string) ([]allocate.Usage, error) {
	// Names carry the date and time, so their order is the order of the sessions.
	names, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	slices.Reverse(names)
	// One record shows every window at once, so only the newest one is used.
	// Older records would add windows that may no longer apply.
	var rows []allocate.Usage
	var source string
	for _, name := range names[:min(len(names), 20)] {
		found, err := lastRecord(name, agent)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 && (len(rows) == 0 || found[0].ReadAt.After(rows[0].ReadAt)) {
			rows, source = found, name
		}
	}
	if len(rows) == 0 {
		return nil, errors.New("Codex の記録に利用枠がありません。")
	}
	// A session that began before the last sign-in may still report another
	// account, even in later records. Without the file, nothing can tell.
	info, err := os.Stat(filepath.Join(home, "auth.json"))
	if err != nil {
		return nil, errors.New("Codex のログイン情報のファイルを確かめられないので、利用枠の記録を使いません。")
	}
	begun, err := sessionStart(source)
	if err != nil {
		return nil, err
	}
	if signed := info.ModTime(); begun.Before(signed) || rows[0].ReadAt.Before(signed) {
		return nil, errors.New("Codex の利用枠の記録が、最後のログイン更新より前に始めた会話のものです。新しい会話で一度使ってから読み直してください。")
	}
	return rows, nil
}

// sessionStart reads the time in the first line. The rest of the line is dropped.
func sessionStart(name string) (time.Time, error) {
	bad := errors.New("Codex の会話の開始時刻を読めません。")
	f, err := os.Open(name)
	if err != nil {
		return time.Time{}, bad
	}
	defer f.Close()
	line, err := bufio.NewReader(io.LimitReader(f, 8<<20)).ReadBytes('\n')
	if err != nil {
		return time.Time{}, bad
	}
	var first struct {
		Type    string `json:"type"`
		Payload struct {
			Timestamp time.Time `json:"timestamp"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &first) != nil || first.Type != "session_meta" || first.Payload.Timestamp.IsZero() {
		return time.Time{}, bad
	}
	return first.Payload.Timestamp, nil
}

// lastRecord reads backwards. A complete line that should hold a record but does
// not is an error: an older record would hide what the newer one says.
func lastRecord(name, agent string) ([]allocate.Usage, error) {
	const limit = 8 << 20
	tail, cut, err := lastBytes(name, limit)
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(tail, []byte("\n"))
	lines = lines[:len(lines)-1] // Empty, or still being written.
	if cut && len(lines) > 0 {
		lines = lines[1:]
	}
	for _, line := range slices.Backward(lines) {
		if !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		if found, ok, err := allocate.ReadCodex(bytes.TrimSpace(line), agent); err != nil || ok {
			return found, err
		}
	}
	return nil, nil
}

func lastBytes(name string, limit int64) (tail []byte, cut bool, err error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if _, err = f.Seek(max(0, info.Size()-limit), io.SeekStart); err != nil {
		return nil, false, err
	}
	tail, err = io.ReadAll(io.LimitReader(f, limit))
	return tail, info.Size() > limit, err
}

func codexHome() (string, error) {
	if home := os.Getenv("CODEX_HOME"); filepath.IsAbs(home) {
		return home, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".codex"), err
}
