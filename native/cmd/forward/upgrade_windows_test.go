package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Rebuild a pinned historical release offline. Only the current checkout
// and disposable directories are used, never the selected installation.
func TestVersionRoundTrip(t *testing.T) {
	const prior = "bb7dbee22e54eb06366cc347baa64e93771b9666" // v0.3.0-rc.11
	if os.Getenv("AI_ORG_TEST_UPGRADE") != "1" {
		t.Skip("requires local release history")
	}
	base := t.TempDir()
	data := filepath.Join(base, "架空 data")
	folder := filepath.Join(data, "cases", sampleID)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.MkdirAll(folder, 0700))
	write := func(path, text string) { t.Helper(); must(os.WriteFile(path, []byte(text), 0600)) }
	write(filepath.Join(folder, "TASK.json"), `{"id":"`+sampleID+`","title":"sample","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`)
	archive, e := exec.Command("git", "-C", "../../..", "archive", "--format=zip", prior, "--", "native").Output()
	must(e)
	z, e := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	must(e)
	src := filepath.Join(base, "source")
	for _, f := range z.File {
		if !f.FileInfo().IsDir() && !f.Mode().IsRegular() {
			t.Fatal("unexpected archive entry")
		}
	}
	must(os.CopyFS(src, z))
	build := func(dir, pkg, out string) {
		t.Helper()
		c := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", out, pkg)
		c.Dir = dir
		c.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOTOOLCHAIN=local")
		if raw, e := c.CombinedOutput(); e != nil {
			t.Fatal(e, string(raw))
		}
	}
	old, newer := filepath.Join(base, "版 1"), filepath.Join(base, "版 2")
	binary := func(dir string) string { return filepath.Join(dir, "native", "ai-org.exe") }
	ai, hub := filepath.Join(data, "ai_org.exe"), filepath.Join(data, "workspace_hub.exe")
	build(".", ".", ai)
	read := func(file string) []byte { b, e := os.ReadFile(file); must(e); return b }
	must(os.WriteFile(hub, read(ai), 0700))
	build(filepath.Join(src, "native"), "./cmd/ai-org", binary(old))
	pointer := filepath.Join(data, "ai-org-home.txt")
	task := filepath.Join(folder, "TASK.json")
	original := read(task)
	check := func(home string, ok bool) {
		t.Helper()
		write(pointer, home)
		for _, x := range []struct {
			exe  string
			args []string
		}{{ai, []string{"status", "--case", sampleID, "--json"}}, {hub, []string{"work-state", "--case", sampleID}}} {
			c := exec.Command(x.exe, x.args...)
			c.Dir = base
			c.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "PATH=" + data, "TEMP=" + base, "TMP=" + base, "USERPROFILE=" + base, "AI_ORG_HOME=" + old, "AI_ORG_DATA=" + base}
			b, e := c.Output()
			// Both releases may create a synchronization gate on status reads.
			// Neither may acquire ownership or change the task.
			if !bytes.Equal(original, read(task)) {
				t.Fatal("task changed")
			}
			entries, err := os.ReadDir(filepath.Join(folder, ".editing"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() != "gate" || !entry.Type().IsRegular() {
					t.Fatal("unexpected editing record")
				}
			}
			if !ok {
				if e == nil || c.ProcessState == nil || c.ProcessState.ExitCode() != 1 || len(b) != 0 {
					t.Fatal("unexpected fallback")
				}
				continue
			}
			must(e)
			var state struct{ Phase string }
			if json.Unmarshal(b, &state) != nil || state.Phase != "active" {
				t.Fatal("unexpected state")
			}
		}
	}
	check(old, true)
	check(newer, false)
	build("../ai-org", ".", binary(newer))
	if bytes.Equal(read(binary(old)), read(binary(newer))) {
		t.Fatal("identical releases")
	}
	check(newer, true)
	// Pin one reader to each build so scheduler timing cannot silently
	// select the same version for both sides. Do not race pointer writes.
	mixedReads(t, base, data, binary(old), binary(newer))
	mixedClaims(t, binary(old), binary(newer))
	check(newer, true)
	must(os.Remove(binary(newer)))
	check(newer, false)
	check(old, true)
}
