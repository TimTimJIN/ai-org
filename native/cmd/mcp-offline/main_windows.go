// Command mcp-offline is a Windows compatibility probe for synthetic data only.
// It never loads a deployment configuration, starts a listener or uses credentials.
package main

import (
	"ai-org/native/extensions/mcp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func regular(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var attrs syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &attrs) == nil && attrs.NumberOfLinks == 1
}
func safeFiles(dir string) bool {
	for _, name := range []string{"server.lock", "state.sqlite3-wal", "state.sqlite3-shm", "state.sqlite3-journal"} {
		path := filepath.Join(dir, name)
		if _, e := os.Lstat(path); !os.IsNotExist(e) && !regular(path) {
			return false
		}
	}
	folder := filepath.Join(dir, "audit-archive")
	info, e := os.Lstat(folder)
	if os.IsNotExist(e) {
		return true
	}
	if e != nil || !info.IsDir() {
		return false
	}
	files, e := os.ReadDir(folder)
	if e != nil {
		return false
	}
	for _, f := range files {
		if !regular(filepath.Join(folder, f.Name())) {
			return false
		}
	}
	return true
}

func synthetic(dir string) bool {
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) {
		return false
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !strings.EqualFold(resolved, dir) {
		return false
	}
	rel, err := filepath.Rel(temp, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return false
	}
	marker := filepath.Join(dir, "synthetic.marker")
	if !regular(marker) || !regular(filepath.Join(dir, "state.sqlite3")) {
		return false
	}
	b, err := os.ReadFile(marker)
	return err == nil && string(b) == "temporary-only" && safeFiles(dir)
}
func dispatch(ctx context.Context, s mcp.Store, command string) (any, error) {
	switch command {
	case "pending":
		return s.Pending(ctx)
	case "verify-audit":
		return s.VerifyAudit(ctx)
	case "check-jobs":
		return s.InspectJobs(ctx)
	case "check-bindings":
		return s.CheckBindings(ctx)
	case "status":
		return s.FixtureStatus(ctx)
	case "archive-audit":
		return s.ArchiveWhileStopped(ctx)
	default:
		return nil, mcp.ErrUnavailable
	}
}
func run(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	if len(args) == 1 && args[0] == "tool-contracts" {
		if json.NewEncoder(out).Encode(mcp.ToolContracts()) != nil {
			return 1
		}
		return 0
	}
	if len(args) == 1 && (args[0] == "new-fixture" || args[0] == "self-test") {
		return create(ctx, args[0], out, diagnostics)
	}
	if !fixtureArgs(args) {
		fmt.Fprintln(diagnostics, "usage: mcp-offline new-fixture | self-test | tool-contracts | --fixture DIR {pending,verify-audit,status,check-bindings,check-jobs,archive-audit} | --fixture DIR {show-draft PROJECT DRAFT|confirm-case PROJECT DRAFT DIGEST|bind-case PROJECT CASE|publish PROJECT CASE NAME}")
		return 2
	}
	if !synthetic(args[1]) {
		fmt.Fprintln(diagnostics, "ai-org MCP: isolated fixture required")
		return 1
	}
	s := mcp.Store{Path: filepath.Join(args[1], "state.sqlite3")}
	result, e := manage(ctx, s, args[2:])
	if e != nil || json.NewEncoder(out).Encode(result) != nil {
		fmt.Fprintln(diagnostics, "ai-org MCP: offline operation failed")
		return 1
	}
	return 0
}
func main() { os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)) }

func validCommand(command string) bool {
	switch command {
	case "pending", "verify-audit", "archive-audit", "status", "check-bindings", "check-jobs":
		return true
	}
	return false
}
