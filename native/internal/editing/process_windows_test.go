//go:build windows

package editing

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"ai-org/native/internal/casestore"
)

// A separate test process per claimant. No token is written to stdout or disk.
func TestProcessClaim(t *testing.T) {
	if base := os.Getenv("AI_ORG_TEST_CLAIMANT"); base != "" {
		marker, err := os.ReadFile(filepath.Join(base, "test-only"))
		if err != nil || len(marker) != 32 || string(marker) != os.Getenv("AI_ORG_TEST_FIXTURE") {
			t.Fatal("missing test marker")
		}
		client := openCase(t, base)
		fmt.Println("ready")
		var signal [1]byte
		if _, e := io.ReadFull(os.Stdin, signal[:]); e != nil || signal[0] != '!' {
			t.Fatal("bad start")
		}
		token, err := client.Acquire("並行試験")
		if err == nil {
			must(client.Verify(token))
			fmt.Println("won")
		} else if f, ok := err.(*failure); ok && f.kind == "value" {
			fmt.Println("held")
		} else if errors.Is(err, casestore.ErrBusy) {
			fmt.Println("busy")
		} else {
			t.Fatal(err)
		}
		return
	}
	m, base := fixture(t)
	id := newID()
	must(os.WriteFile(filepath.Join(base, "test-only"), []byte(id), 0600))
	exe, e := os.Executable()
	must(e)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type worker struct {
		cmd *exec.Cmd
		in  io.WriteCloser
		out *bufio.Scanner
	}
	var clients [8]worker
	for i := range clients {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestProcessClaim$")
		cmd.Env = append(os.Environ(), "AI_ORG_TEST_CLAIMANT="+base, "AI_ORG_TEST_FIXTURE="+id)
		in, e := cmd.StdinPipe()
		must(e)
		out, e := cmd.StdoutPipe()
		must(e)
		must(cmd.Start())
		clients[i] = worker{cmd, in, bufio.NewScanner(out)}
	}
	for _, w := range clients {
		if !w.out.Scan() || w.out.Text() != "ready" {
			t.Fatal("worker setup")
		}
	}
	for _, w := range clients {
		_, e := w.in.Write([]byte("!"))
		must(e)
		w.in.Close()
	}
	winners, held, busy := 0, 0, 0
	for _, w := range clients {
		for w.out.Scan() {
			switch w.out.Text() {
			case "won":
				winners++
			case "held":
				held++
			case "busy":
				busy++
			}
		}
		must(w.out.Err())
		must(w.cmd.Wait())
	}
	if winners != 1 || held+busy != 7 {
		t.Fatal(winners, held, busy)
	}
	_, e = m.Acquire("new")
	if f, ok := e.(*failure); !ok || f.kind != "value" {
		t.Fatal("claim did not survive process exit")
	}
}
