package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Finish checks the local date in a separate call or process. Cover midnight
// between writing the temporary status and the last finish in the fixture.
func fixtureStatus(now time.Time) []byte {
	return []byte("更新: " + now.Format(time.DateOnly) + "\n更新: " + now.AddDate(0, 0, 1).Format(time.DateOnly) + "\n")
}

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func setup(t *testing.T) (string, string) {
	root := t.TempDir()
	t.Setenv("AI_ORG_DATA", root)
	t.Setenv("AI_ORG_TOKEN_DIR", filepath.Join(root, "tokens"))
	t.Setenv("AI_ORG_TOKEN_FILE", "")
	return sampleCases(t, root)
}

func sampleCases(t *testing.T, root string) (string, string) {
	t.Helper()
	create := func(n int) string {
		id := fmt.Sprintf("case-%032x", n)
		dir := filepath.Join(root, "cases", id)
		check(t, os.MkdirAll(dir, 0700))
		check(t, os.WriteFile(filepath.Join(dir, "TASK.json"), []byte(fmt.Sprintf(`{"id":"%s","title":"作業","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`, id)), 0600))
		return id
	}
	return create(1), create(2)
}
func command(t *testing.T, cmd, id string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	check(t, run(append([]string{cmd, "--case", id}, args...), &out))
	return out.String()
}
func TestSessions(t *testing.T) {
	a, b := setup(t)
	path := filepath.Join(t.TempDir(), "parent.token")
	command(t, "start", a, "--agent", "Codex 親", "--token-file", path)
	t.Setenv("AI_ORG_TOKEN_FILE", path)
	command(t, "start", a, "--agent", "Codex 親")
	var out bytes.Buffer
	if run([]string{"start", "--case", b, "--agent", "Codex 子", "--token-file", path}, &out) == nil {
		t.Fatal("reused parent path")
	}
	command(t, "guard", a)
	log := command(t, "start", b, "--agent", "Codex 子")
	paths, e := filepath.Glob(filepath.Join(os.Getenv("AI_ORG_TOKEN_DIR"), b+"-*.token"))
	check(t, e)
	if len(paths) != 1 || !strings.Contains(log, paths[0]) {
		t.Fatal("missing distinct child path")
	}
	child := paths[0]
	var status editing.Status
	raw := command(t, "status", b, "--json")
	check(t, json.Unmarshal([]byte(raw), &status))
	if status.Mine || status.Owner == nil || *status.Owner != "Codex 子" || strings.Contains(raw+log, readToken(child)) || strings.Contains(raw+log, readToken(path)) {
		t.Fatal("cross-case credential or leaked credential")
	}
	if run([]string{"guard", "--case", b}, &out) == nil {
		t.Fatal("foreign token accepted")
	}
	command(t, "guard", b, "--token-file", child)
	command(t, "finish", b, "--token-file", child, "--status-unchanged")
	if _, e = os.Stat(child); !os.IsNotExist(e) {
		t.Fatal("missing cleanup")
	}
	command(t, "guard", a)
	if run([]string{"finish", "--case", a}, &out) == nil {
		t.Fatal("missing status accepted")
	}
	dir := filepath.Join(os.Getenv("AI_ORG_DATA"), "cases", a)
	check(t, os.WriteFile(filepath.Join(dir, "STATUS.md"), fixtureStatus(time.Now()), 0600))
	command(t, "finish", a)
}
func TestConcurrentPaths(t *testing.T) {
	a, b := setup(t)
	path := filepath.Join(t.TempDir(), "shared.token")
	done := make(chan error, 2)
	for _, id := range []string{a, b} {
		go func() {
			done <- run([]string{"start", "--case", id, "--agent", "Codex", "--token-file", path}, new(bytes.Buffer))
		}()
	}
	if (<-done == nil) == (<-done == nil) {
		t.Fatal("expected exactly one acquisition")
	}
	count := 0
	for _, id := range []string{a, b} {
		var s editing.Status
		check(t, json.Unmarshal([]byte(command(t, "status", id, "--json", "--token-file", path)), &s))
		if s.Owner != nil {
			if !s.Mine {
				t.Fatal("orphan")
			}
			count++
		}
	}
	if count != 1 {
		t.Fatal("owner count", count)
	}
}
func checkDirectionStatus(t *testing.T, id string, need bool) {
	t.Helper()
	want := "False"
	if need {
		want = "True"
	}
	if !strings.Contains(command(t, "status", id), "\n方針確認が必要："+want+"\n") {
		t.Fatal("unexpected direction confirmation text")
	}
	var status struct {
		Need *bool `json:"needs_direction_confirmation"`
	}
	check(t, json.Unmarshal([]byte(command(t, "status", id, "--json")), &status))
	if status.Need == nil || *status.Need != need {
		t.Fatal("unexpected direction confirmation JSON")
	}
}

func TestPause(t *testing.T) {
	id, _ := setup(t)
	p := filepath.Join(t.TempDir(), "a.token")
	command(t, "start", id, "--agent", "Codex", "--token-file", p)
	t.Setenv("AI_ORG_TOKEN_FILE", p)
	store, e := casestore.Open(filepath.Join(os.Getenv("AI_ORG_DATA"), "cases"), id)
	check(t, e)
	defer store.Close()
	m := editing.New(store)
	_, e = m.RequestPause()
	check(t, e)
	if run([]string{"guard", "--case", id}, new(bytes.Buffer)) == nil {
		t.Fatal("paused write")
	}
	command(t, "pause-ack", id)
	s, e := m.Status("")
	check(t, e)
	checkDirectionStatus(t, id, false)
	_, e = m.Resume(*s.RequestID, "再開")
	check(t, e)
	if run([]string{"guard", "--case", id}, new(bytes.Buffer)) == nil {
		t.Fatal("unconfirmed write")
	}
	checkDirectionStatus(t, id, true)
	if !strings.Contains(command(t, "start", id, "--agent", "Codex"), "再開") {
		t.Fatal("direction")
	}
	checkDirectionStatus(t, id, false)
	command(t, "guard", id)
	command(t, "finish", id, "--status-unchanged")
}

// A pause can arrive between committing ownership and rechecking the case.
// Use the first output write after acquisition as a deterministic barrier.
type pauseOnGrant struct {
	bytes.Buffer
	pause func()
}

func (w *pauseOnGrant) Write(b []byte) (int, error) {
	n, err := w.Buffer.Write(b)
	if w.pause != nil && strings.Contains(w.String(), "編集権を取得しました") {
		pause := w.pause
		w.pause = nil
		pause()
	}
	return n, err
}

func TestPauseDuringStart(t *testing.T) {
	id, _ := setup(t)
	store, err := casestore.Open(filepath.Join(os.Getenv("AI_ORG_DATA"), "cases"), id)
	check(t, err)
	defer store.Close()
	m := editing.New(store)
	path := filepath.Join(t.TempDir(), "session.token")
	out := &pauseOnGrant{pause: func() {
		_, err := m.RequestPause()
		check(t, err)
	}}
	err = run([]string{"start", "--case", id, "--agent", "Codex fixture", "--token-file", path}, out)
	if err == nil || out.pause != nil || !strings.Contains(out.String(), path) || strings.Contains(out.String(), "方針（direction）") {
		t.Fatal("start must stop with the grant path available")
	}
	if !strings.Contains(err.Error(), "pause-ack") || !strings.Contains(err.Error(), "編集権を保持") {
		t.Fatal("missing stop instructions")
	}
	other := filepath.Join(t.TempDir(), "unrelated.token")
	err = run([]string{"start", "--case", id, "--agent", "Codex other", "--token-file", other}, new(bytes.Buffer))
	if err == nil || strings.Contains(err.Error(), "pause-ack") {
		t.Fatal("nonowner must not be asked to acknowledge")
	}
	if _, err := os.Lstat(other); !os.IsNotExist(err) {
		t.Fatal("unexpected second grant")
	}
	t.Setenv("AI_ORG_TOKEN_FILE", path)
	if run([]string{"guard", "--case", id}, new(bytes.Buffer)) == nil {
		t.Fatal("write allowed while paused")
	}
	command(t, "pause-ack", id)
	s, err := m.Status("")
	check(t, err)
	if s.Phase != "acknowledged" || s.RequestID == nil {
		t.Fatal("no acknowledgement")
	}
	_, err = m.Resume(*s.RequestID, "合成方針")
	check(t, err)
	if run([]string{"guard", "--case", id}, new(bytes.Buffer)) == nil {
		t.Fatal("unconfirmed write")
	}
	if !strings.Contains(command(t, "start", id, "--agent", "Codex fixture"), "合成方針") {
		t.Fatal("missing direction")
	}
	command(t, "guard", id)
	command(t, "finish", id, "--status-unchanged")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("grant not cleared")
	}
}

func TestSessionTextStatus(t *testing.T) {
	path, owner, since, request := "private-path", "fixture", "then", "request"
	for _, tc := range []struct {
		s             editing.Status
		token, holder string
		paused        bool
	}{
		{editing.Status{State: "active"}, "未指定", "なし", false},
		{editing.Status{State: "active", TokenFile: &path, RequestID: &request}, "無効", "なし", false},
		{editing.Status{State: "paused", RequestID: &request, Owner: &owner, Since: &since, TokenFile: &path, Mine: true, Needs: true}, "有効", "fixture（then）", true},
	} {
		var b bytes.Buffer
		check(t, writeSessionStatus(&b, tc.s))
		got := b.String()
		if strings.Contains(got, path) || strings.Contains(got, "停止要求ID：request\n") != tc.paused || !strings.HasSuffix(got, "編集権の保持者："+tc.holder+"\nこの会話のトークン："+tc.token+"\n") {
			t.Fatal("unexpected status text")
		}
	}
}
