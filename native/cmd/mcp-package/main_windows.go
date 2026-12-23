// Command mcp-package builds and checks an offline Windows probe, never a deployment.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

const binary = "mcp-offline.exe"
const guide = "ai-org MCP offline probe (Windows)\r\nRun .\\mcp-offline.exe self-test in a private temporary directory.\r\nThe fixture is created under TEMP. No listener or live configuration.\r\nUse .\\mcp-offline.exe tool-contracts to list available tool schemas.\r\n"

var invalid = errors.New("invalid offline package")

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func pack(exe []byte) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, entry := range []struct {
		name string
		body []byte
	}{
		{binary, exe}, {"README.txt", []byte(guide)}, {"SHA256SUMS", []byte(digest(exe) + "  " + binary + "\n")},
	} {
		w, e := z.Create(entry.name)
		if e != nil {
			return nil, e
		}
		if _, e = w.Write(entry.body); e != nil {
			return nil, e
		}
	}
	if e := z.Close(); e != nil {
		return nil, e
	}
	return buf.Bytes(), nil
}

// The expected digest comes from the fresh build, never from the archive.
func checkedBinary(data []byte, want string) ([]byte, error) {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) != 3 {
		return nil, invalid
	}
	names := []string{binary, "README.txt", "SHA256SUMS"}
	var parts [3][]byte
	for i, f := range z.File {
		if f.Name != names[i] || !f.Mode().IsRegular() || f.UncompressedSize64 > 64<<20 {
			return nil, invalid
		}
		parts[i], e = readEntry(f)
		if e != nil {
			return nil, e
		}
	}
	if digest(parts[0]) != want || string(parts[1]) != guide || string(parts[2]) != want+"  "+binary+"\n" {
		return nil, invalid
	}
	return parts[0], nil
}

func readEntry(f *zip.File) ([]byte, error) {
	r, e := f.Open()
	if e != nil {
		return nil, invalid
	}
	b, e := io.ReadAll(io.LimitReader(r, (64<<20)+1))
	if r.Close() != nil || e != nil || len(b) > 64<<20 {
		return nil, invalid
	}
	return b, nil
}

func runProbe(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, filepath.Join(dir, binary), args...)
	cmd.Dir = dir
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + dir, "TMP=" + dir, "PATH="}
	return cmd.Output()
}
func smoke(ctx context.Context, dir string, exe []byte) error {
	if err := os.WriteFile(filepath.Join(dir, binary), exe, 0700); err != nil {
		return err
	}
	b, e := runProbe(ctx, dir, "tool-contracts")
	var tools []struct{ Name string }
	if e != nil || json.Unmarshal(b, &tools) != nil || len(tools) != 11 {
		return invalid
	}
	return verifyReopen(ctx, dir)
}
func verifyReopen(ctx context.Context, dir string) error {
	b, e := runProbe(ctx, dir, "self-test")
	var reply struct {
		Fixture string
		Audit   struct {
			Events, Segments int
			Head             string
		}
	}
	if e != nil || json.Unmarshal(b, &reply) != nil || reply.Audit.Events != 9 || reply.Audit.Segments != 1 || reply.Audit.Head == "" {
		return invalid
	}
	rel, e := filepath.Rel(dir, reply.Fixture)
	if e != nil || !filepath.IsLocal(rel) || filepath.Base(rel) != rel || rel == "." {
		return invalid
	}
	b, e = runProbe(ctx, dir, "--fixture", reply.Fixture, "verify-audit")
	var reopened struct {
		Events, Segments int
		Head             string
	}
	if e != nil || json.Unmarshal(b, &reopened) != nil || reopened != reply.Audit {
		return invalid
	}
	return nil
}

type report struct {
	Archive      string `json:"archive"`
	SHA256       string `json:"sha256"`
	BinarySHA256 string `json:"binary_sha256"`
}

func build(ctx context.Context) (report, error) {
	work, e := os.MkdirTemp("", "ai-org-mcp-build-")
	if e != nil {
		return report{}, e
	}
	defer os.RemoveAll(work)
	out := filepath.Join(work, binary)
	cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-trimpath", "-mod=readonly", "-o", out, "./cmd/mcp-offline")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=", "GOOS=windows", "GOARCH="+runtime.GOARCH)
	cmd.Stderr = os.Stderr
	if e = cmd.Run(); e != nil {
		return report{}, e
	}
	exe, e := os.ReadFile(out)
	if e != nil {
		return report{}, e
	}
	data, e := pack(exe)
	if e != nil {
		return report{}, e
	}
	return verifyAndSave(ctx, data, digest(exe))
}

func verifyAndSave(ctx context.Context, data []byte, want string) (report, error) {
	exe, e := checkedBinary(data, want)
	if e != nil {
		return report{}, e
	}
	tmp, e := os.MkdirTemp("", "ai-org-mcp-check-")
	if e != nil {
		return report{}, e
	}
	defer os.RemoveAll(tmp)
	if e = smoke(ctx, tmp, exe); e != nil {
		return report{}, e
	}
	dir, e := os.MkdirTemp("", "ai-org-mcp-package-")
	if e != nil {
		return report{}, e
	}
	path := filepath.Join(dir, "mcp-offline-windows-"+runtime.GOARCH+".zip")
	if e = os.WriteFile(path, data, 0600); e != nil {
		return report{}, e
	}
	saved, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(saved, data) {
		return report{}, invalid
	}
	return report{path, digest(saved), want}, nil
}
func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: go run ./cmd/mcp-package")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	result, e := build(ctx)
	cancel()
	if e != nil || json.NewEncoder(os.Stdout).Encode(result) != nil {
		fmt.Fprintln(os.Stderr, "offline package check failed", e)
		os.Exit(1)
	}
}
