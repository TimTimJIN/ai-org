//go:build windows

package editing

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ai-org/native/internal/casestore"
)

const testID = "case-0123456789abcdef0123456789abcdef"

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func fixture(t *testing.T) (*Manager, string) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, testID)
	must(os.Mkdir(dir, 0700))
	b, _ := json.Marshal(object{"id": testID, "title": "作業", "created_at": "t", "objective": "o", "acceptance": "a", "schema_version": 1})
	must(os.WriteFile(filepath.Join(dir, "TASK.json"), b, 0600))
	m := openCase(t, base)
	return m, base
}

func openCase(t *testing.T, base string) *Manager {
	t.Helper()
	s, err := casestore.Open(base, testID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return New(s)
}

func TestExclusiveClaim(t *testing.T) {
	m, base := fixture(t)
	const count = 12
	var contenders [count]*Manager
	for i := range contenders {
		contenders[i] = openCase(t, base)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	winners := make(chan string, count)
	for _, client := range contenders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			token, err := client.Acquire("  Codex 利用者  ")
			if err == nil {
				winners <- token
			} else if token != "" {
				t.Error("token issued after rejection")
			}
		}()
	}
	close(start)
	wg.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatal("winners", len(winners))
	}
	secret := <-winners
	b, e := m.store.Read(ownerFile)
	must(e)
	var o map[string]string
	must(json.Unmarshal(b, &o))
	if len(secret) != 64 || bytes.Contains(b, []byte(secret)) || o["proof"] != fmt.Sprintf("%x", sha256.Sum256([]byte(secret))) || o["agent"] != "Codex 利用者" || !recordID.MatchString(o["claim_id"]) {
		t.Fatal("invalid claim record")
	}
	must(m.Verify(secret))
	if m.Verify("wrong") == nil || m.Release("wrong") == nil {
		t.Fatal("wrong token accepted")
	}
	sentinel := errors.New("callback")
	calls := 0
	err := m.WithWrite(secret, func() error { calls++; return sentinel })
	if !errors.Is(err, sentinel) || calls != 1 {
		t.Fatal("edit repeated or failed")
	}
	must(m.Release(secret))
	if _, err = m.store.Read(ownerFile); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("owner remains")
	}
	replacement, e := m.Acquire("Claude Code B")
	must(e)
	if replacement == secret || m.Release(secret) == nil {
		t.Fatal("stale token")
	}
	must(m.Release(replacement))
}

func TestClaimRejectsBrokenRecords(t *testing.T) {
	m, _ := fixture(t)
	for _, s := range []string{"", " \t\n", strings.Repeat("あ", 101), string([]byte{0xff})} {
		if _, e := m.Acquire(s); e == nil {
			t.Fatal("invalid agent")
		}
	}
	for _, file := range []string{controlFile, ownerFile} {
		for _, raw := range [][]byte{[]byte("null"), []byte("{"), []byte("{}"), {0xff}} {
			must(m.store.Create(file, raw))
			if _, err := m.Acquire("a"); err == nil {
				t.Fatal("invalid record accepted")
			}
			b, e := m.store.Read(file)
			must(e)
			if !bytes.Equal(b, raw) {
				t.Fatal("corrupt original modified")
			}
			must(m.store.Remove(file))
		}
	}
}

func TestLegacyOwner(t *testing.T) {
	m, _ := fixture(t)
	secret := "synthetic-old-client"
	record := object{"agent": "旧担当", "since": "legacy", "claim_id": newID(), "proof": fmt.Sprintf("%x", sha256.Sum256([]byte(secret))), "extra": true}
	b, e := json.Marshal(record)
	must(e)
	must(m.store.Create(ownerFile, b))
	must(m.Verify(secret))
	must(m.Release(secret))
}

func TestPermissionLifecycle(t *testing.T) {
	m, _ := fixture(t)
	token, e := m.Acquire("Codex A")
	must(e)
	raw, e := m.RequestPause()
	must(e)
	var v object
	must(json.Unmarshal(raw, &v))
	rid := v["request_id"].(string)
	deny := func() {
		if e := m.WithWrite(token, func() error { t.Fatal("write permitted"); return nil }); e == nil {
			t.Fatal("missing denial")
		}
	}
	deny()
	if m.Release(token) == nil {
		t.Fatal("release before pause acknowledgement")
	}
	if _, e = m.AcknowledgePause(token, "old"); e == nil {
		t.Fatal("stale pause")
	}
	_, e = m.AcknowledgePause(token, rid)
	must(e)
	must(m.Release(token))
	if _, e = m.Acquire("next"); e == nil {
		t.Fatal("claim during pause")
	}
	_, e = m.Resume(rid, "再開")
	must(e)
	token, e = m.Acquire("next")
	must(e)
	deny()
	if _, e = m.ConfirmDirection(token, "old"); e == nil {
		t.Fatal("stale confirmation")
	}
	_, e = m.ConfirmDirection(token, rid)
	must(e)
	must(m.WithWrite(token, func() error { return nil }))
	must(m.Release(token))
}

func TestValidationBeforeSnapshot(t *testing.T) {
	m, base := fixture(t)
	must(os.Mkdir(filepath.Join(base, testID, ".editing"), 0700))
	must(os.WriteFile(filepath.Join(base, testID, ".editing", ownerFile), make([]byte, maxBytes+1), 0600))
	_, a := m.Acquire("  ")
	_, d := m.Resume("", strings.Repeat("方", 12001))
	_, o := m.View()
	for want, e := range map[string]error{"100文字": a, "12,000文字": d, "200KB": o} {
		var f *failure
		if !errors.As(e, &f) || f.kind != "value" || !strings.Contains(f.message, want) {
			t.Errorf("want %s, got %v", want, e)
		}
	}
}
