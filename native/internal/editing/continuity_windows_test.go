//go:build windows

package editing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestDeathUnderGate(t *testing.T) {
	if base := os.Getenv("AI_ORG_NATIVE_CHECK_HOLDER"); base != "" {
		m := openCase(t, base)
		b, e := io.ReadAll(io.LimitReader(os.Stdin, 65))
		must(e)
		if len(b) != 64 {
			t.Fatal("bad fixture")
		}
		must(m.WithWrite(string(b), func() error { os.Exit(77); return nil }))
		t.Fatal("expected exit")
	}
	m, base := fixture(t)
	token, e := m.Acquire("Go A")
	must(e)
	before, e := m.store.Read(ownerFile)
	must(e)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	exe, e := os.Executable()
	must(e)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDeathUnderGate$")
	cmd.Env = append(os.Environ(), "AI_ORG_NATIVE_CHECK_HOLDER="+base)
	cmd.Stdin = strings.NewReader(token)
	var exit *exec.ExitError
	if !errors.As(cmd.Run(), &exit) || exit.ExitCode() != 77 {
		t.Fatal("worker did not exit while holding gate")
	}
	next := openCase(t, base)
	must(next.Verify(token))
	if _, e = next.Acquire("Go B"); e == nil {
		t.Fatal("process death dropped ownership")
	}
	after, e := next.store.Read(ownerFile)
	must(e)
	if !bytes.Equal(before, after) {
		t.Fatal("claim changed")
	}
	must(next.Release(token))
}

func TestResumeLimit(t *testing.T) {
	m, _ := fixture(t)
	for _, number := range []string{"1E5", "1.000000000E5", "100000", "-0"} {
		for offset := -7; offset <= 7; offset++ {
			id := newID()
			old := object{"state": "paused", "direction": "", "request_id": id, "requested_at": "t", "n": json.Number(number), "pad": ""}
			after := copyObj(old)
			after["state"] = "active"
			after["confirmation"] = nil
			after["resumed_at"] = stamp()
			if number == "-0" {
				after["n"] = json.Number("0")
			} else if number != "100000" {
				after["n"] = json.Number("100000.0")
			}
			want, e := json.MarshalIndent(after, "", "  ")
			must(e)
			old["pad"] = strings.Repeat("x", maxBytes+offset-len(want))
			raw, e := json.Marshal(old)
			must(e)
			must(m.store.Replace(controlFile, raw))
			_, err := m.Resume(id, "")
			actual, e := m.store.Read(controlFile)
			must(e)
			if offset <= 0 {
				if err != nil || len(actual) != maxBytes+offset {
					t.Fatal(number, offset, err, len(actual))
				}
			} else if err == nil || !bytes.Equal(actual, raw) {
				t.Fatal("overrun", number, offset)
			}
		}
	}
}
