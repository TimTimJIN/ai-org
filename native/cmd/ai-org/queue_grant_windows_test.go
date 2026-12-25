package main

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The issuer is a separate process that only repeats a prepared frame. It gets
// no key, workspace or inherited configuration.
func TestGrantSyntheticIssuer(t *testing.T) {
	mode := os.Getenv("GRANT_TEST_CHILD")
	if mode == "" {
		t.Skip("subprocess only")
	}
	raw, e := os.ReadFile("frame")
	if e != nil {
		os.Exit(4)
	}
	switch mode {
	case "frame-truncated":
		raw = raw[:len(raw)-1]
	case "frame-trailing":
		raw = append(raw, '\n')
	}
	if _, e = os.Stdout.Write(raw); e != nil {
		os.Exit(5)
	}
	if mode == "frame-hang" {
		time.Sleep(30 * time.Second)
	}
	if mode == "frame-exit" {
		os.Exit(17)
	}
	os.Exit(0)
}

type issuer struct {
	io.ReadCloser
	cmd    *exec.Cmd
	cancel context.CancelFunc
}

func (p issuer) Close() error {
	defer p.cancel()
	return errors.Join(p.ReadCloser.Close(), p.cmd.Wait())
}

// issuerProcess signs a fresh decision, then has a new process deliver it.
func issuerProcess(t *testing.T, mode string, decide func() ([]byte, []byte, []byte, error), sent *int, seen map[int]bool) func() ([]byte, []byte, []byte, error) {
	exe, e := os.Executable()
	check(t, e)
	return bundleSource(func() (io.ReadCloser, error) {
		ticket, window, sig, e := decide()
		if e != nil {
			return nil, e
		}
		if len(sig) == 0 {
			sig = make([]byte, ed25519.SignatureSize)
		}
		dir := t.TempDir()
		if mode != "frame-lost" || *sent == 0 {
			raw := binary.BigEndian.AppendUint32([]byte("QGB1"), uint32(len(ticket)))
			raw = binary.BigEndian.AppendUint32(raw, uint32(len(window)))
			raw = append(append(append(raw, ticket...), window...), sig...)
			check(t, os.WriteFile(filepath.Join(dir, "frame"), raw, 0600))
		}
		limit := 10 * time.Second
		if mode == "frame-hang" {
			limit = time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestGrantSyntheticIssuer$")
		cmd.Dir = dir
		cmd.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + dir, "TMP=" + dir, "PATH=" + dir, "USERPROFILE=" + dir, "LOCALAPPDATA=" + dir, "GRANT_TEST_CHILD=" + mode}
		out, e := cmd.StdoutPipe()
		if e == nil {
			e = cmd.Start()
		}
		if e != nil {
			cancel()
			return nil, e
		}
		seen[cmd.Process.Pid] = true
		return issuer{out, cmd, cancel}, nil
	})
}
