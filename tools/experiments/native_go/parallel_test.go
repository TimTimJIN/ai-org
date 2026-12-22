package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestWorker(t *testing.T) {
	if os.Getenv("AI_ORG_SYNTHETIC_WORKER") != "yes" {
		t.Skip("child only")
	}
	main()
}

type worker struct {
	in  io.WriteCloser
	out *bufio.Reader
	cmd *exec.Cmd
}

func launchWorker(t *testing.T) *worker {
	exe, e := os.Executable()
	must(e)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWorker$")
	cmd.Env = append(os.Environ(), "AI_ORG_SYNTHETIC_WORKER=yes")
	cmd.Stderr = os.Stderr
	in, e := cmd.StdinPipe()
	must(e)
	out, e := cmd.StdoutPipe()
	must(e)
	must(cmd.Start())
	t.Cleanup(func() {
		defer cancel()
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	return &worker{in, bufio.NewReader(out), cmd}
}

func (w *worker) call(q request) object {
	data, err := json.Marshal(q)
	must(err)
	_, err = w.in.Write(append(data, '\n'))
	must(err)
	raw, err := w.out.ReadBytes('\n')
	must(err)
	v, f := pyLoads(raw)
	if f != nil {
		panic(f)
	}
	return v.(object)
}

func TestConcurrent(t *testing.T) {
	fixture(t)
	workers := make([]*worker, 10)
	for i := range workers {
		workers[i] = launchWorker(t)
	}
	busy, observations := 0, 0
	for round := 0; round < 24; round++ {
		rid := fmt.Sprintf("%032x", round+1)
		state := fmt.Sprintf("{\"state\":\"paused\",\"ack\":null,\"direction\":\"旧\",\"requested_at\":\"t\",\"request_id\":\"%s\",\"extra\":[NaN,1E5,-0,123456789012345678901234567890]}", rid)
		putFile("control", []byte(state))
		start := make(chan struct{})
		type reply struct {
			id int
			r  object
		}
		done := make(chan reply, len(workers))
		for i, w := range workers {
			go func() {
				<-start
				q := request{Op: "resume", Fresh: rid, Args: map[string]string{"request_id": rid, "direction": fmt.Sprintf("writer-%d", i)}}
				if i >= 8 {
					q.Op = "view"
				}
				done <- reply{i, w.call(q)}
			}()
		}
		close(start)
		winners := 0
		winner := ""
		for range workers {
			v := <-done
			if v.r["error"] == "busy" {
				busy++
				continue
			}
			if v.id < 8 && v.r["error"] == "value" {
				continue
			}
			if v.r["error"] != nil {
				t.Fatal(v)
			}
			m := v.r["view"].(object)
			if m["request_id"] != rid {
				t.Fatal("stale snapshot")
			}
			if v.id >= 8 {
				observations++
				if !(m["state"] == "active" && strings.HasPrefix(m["direction"].(string), "writer-") && m["phase"] == "active" || m["state"] == "paused" && m["direction"] == "旧" && m["phase"] == "unassigned") {
					t.Fatal("torn snapshot", m)
				}
			} else {
				winners++
				winner = fmt.Sprintf("writer-%d", v.id)
			}
		}
		if winners != 1 {
			t.Fatal("duplicate commit", winners)
		}
		for _, w := range workers {
			v := w.call(request{Op: "view"})
			if v["error"] != nil {
				t.Fatal(v)
			}
			m := v["view"].(object)
			if m["direction"] != winner || m["state"] != "active" || m["request_id"] != rid {
				t.Fatal("divergent snapshot", m)
			}
			a := m["extra"].([]any)
			if a[0] != nonfinite("NaN") || a[1] != json.Number("100000.0") || a[2] != json.Number("0") || a[3] != json.Number("123456789012345678901234567890") {
				t.Fatal(a)
			}
		}
	}
	t.Logf("24 rounds, 8 writers + 2 readers, busy=%d successful overlapping reads=%d, 240 post-commit reads", busy, observations)
}

func TestBoundaries(t *testing.T) {
	fixture(t)
	rid := strings.Repeat("a", 32)
	q := request{Op: "resume", Fresh: rid, Args: map[string]string{"request_id": rid, "direction": ""}}
	for _, n := range []struct{ src, dst string }{{"1E5", "100000.0"}, {"1.000000000E5", "100000.0"}, {"100000", "100000"}, {"-0", "0"}} {
		for offset := -7; offset <= 7; offset++ {
			raw := fmt.Sprintf("{\"state\":\"paused\",\"direction\":\"\",\"request_id\":\"%s\",\"requested_at\":\"t\",\"n\":%s,\"pad\":\"\"}", rid, n.src)
			expected := fmt.Sprintf("{\n  \"confirmation\": null,\n  \"direction\": \"\",\n  \"n\": %s,\n  \"pad\": \"\",\n  \"request_id\": \"%s\",\n  \"requested_at\": \"t\",\n  \"resumed_at\": \"%s\",\n  \"state\": \"active\"\n}", n.dst, rid, stamp())
			data := []byte(raw[:len(raw)-2] + strings.Repeat("x", maxBytes+offset-len(expected)) + "\"}")
			putFile("control", data)
			r := step(q)
			saved := read("control.json")
			if offset > 0 {
				if r["error"] != "value" || !bytes.Equal(saved, data) {
					t.Fatal(n, offset, "overrun")
				}
			} else if r["error"] != nil || len(saved) != maxBytes+offset {
				t.Fatal(n, offset, len(saved), r["error"])
			}
		}
	}
}

func TestGateTimeout(t *testing.T) {
	fixture(t)
	g, e := os.OpenFile("gate", os.O_CREATE|os.O_RDWR, 0600)
	must(e)
	defer g.Close()
	var ov syscall.Overlapped
	ok, _, err := lockFile.Call(g.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if ok == 0 {
		t.Fatal(err)
	}
	w := launchWorker(t)
	q := request{Op: "request_pause"}
	for _, op := range []request{q, {Op: "view"}} {
		if r := w.call(op); r["error"] != "busy" {
			t.Fatal(r)
		}
	}
	if read("control.json") != nil {
		t.Fatal("busy wrote state")
	}
	must(g.Close())
	if r := w.call(q); r["error"] != nil {
		t.Fatal(r)
	}
}
