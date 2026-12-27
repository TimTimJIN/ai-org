//go:build windows

package casestore

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// All tests use a fresh temporary cases folder. They never touch real case data.

const testID = "case-0123456789abcdef0123456789abcdef"

func newCase(t *testing.T, id string) (casesDir, caseDir string) {
	t.Helper()
	casesDir = t.TempDir()
	caseDir = filepath.Join(casesDir, id)
	if err := os.Mkdir(caseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(caseDir, "TASK.json"), task(id, ""))
	return casesDir, caseDir
}

// task is a TASK.json as CaseStore.write_case writes it, with optional extra members.
func task(id, extra string) string {
	return fmt.Sprintf(`{"id": %q, "title": "t", "objective": "o", "acceptance": "a", `+
		`"created_at": "2026-12-22T00:00:00+00:00", "schema_version": 1%s}`, id, extra)
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T, casesDir string) *Store {
	t.Helper()
	s, err := Open(casesDir, testID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J: %v %s", err, out)
	}
}

func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(dir, ".*.tmp"))
	return found
}

func TestOpenRejectsBadArguments(t *testing.T) {
	casesDir, _ := newCase(t, testID)
	for _, id := range []string{"", "case-0123456789ABCDEF0123456789abcdef", "case-0123456789abcdef0123456789abcde",
		"case-0123456789abcdef0123456789abcdef0", `..\` + testID, testID + `\..`, "case-0123456789abcdef0123456789abcdeg"} {
		if _, err := Open(casesDir, id); !errors.Is(err, ErrCase) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := Open(`relative\cases`, testID); !errors.Is(err, ErrUnsafe) {
		t.Errorf("relative casesDir: %v", err)
	}
	if _, err := Open(casesDir, "case-ffffffffffffffffffffffffffffffff"); err == nil {
		t.Error("missing case folder opened")
	}
}

func TestOpenChecksTask(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	path := filepath.Join(caseDir, "TASK.json")
	good := task(testID, "")
	// Accepted: the written form and extra members such as confirmed_by.
	for _, text := range []string{good, task(testID, `, "confirmed_by": {"agent": "a", "via": "b"}`),
		strings.ReplaceAll(good, ", ", ",\n  ")} {
		writeFile(t, path, text)
		s, err := Open(casesDir, testID)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		s.Close()
	}
	bad := map[string]string{
		"other id":        task("case-ffffffffffffffffffffffffffffffff", ""),
		"id key case":     strings.Replace(good, `"id"`, `"ID"`, 1),
		"repeated id":     `{"id": "case-ffffffffffffffffffffffffffffffff", ` + good[1:],
		"repeated title":  task(testID, `, "title": "u"`),
		"schema string":   strings.Replace(good, `"schema_version": 1`, `"schema_version": "1"`, 1),
		"schema float":    strings.Replace(good, `"schema_version": 1`, `"schema_version": 1.0`, 1),
		"schema bool":     strings.Replace(good, `"schema_version": 1`, `"schema_version": true`, 1),
		"schema 2":        strings.Replace(good, `"schema_version": 1`, `"schema_version": 2`, 1),
		"no schema":       strings.Replace(good, `, "schema_version": 1`, ``, 1),
		"title number":    strings.Replace(good, `"title": "t"`, `"title": 1`, 1),
		"no objective":    strings.Replace(good, `"objective": "o", `, ``, 1),
		"acceptance null": strings.Replace(good, `"acceptance": "a"`, `"acceptance": null`, 1),
		"created_at list": strings.Replace(good, `"created_at": "2026-12-22T00:00:00+00:00"`, `"created_at": []`, 1),
		"bom":             "\xef\xbb\xbf" + good,
		"not utf-8":       strings.Replace(good, `"t"`, "\"\xff\"", 1),
		"trailing data":   good + ` {}`,
		"array":           `[]`,
		"broken":          `{broken`,
	}
	for why, text := range bad {
		writeFile(t, path, text)
		if _, err := Open(casesDir, testID); !errors.Is(err, ErrCase) {
			t.Errorf("%s: %v", why, err)
		}
	}
	os.Remove(path)
	if _, err := Open(casesDir, testID); !errors.Is(err, ErrCase) {
		t.Errorf("missing TASK.json: %v", err)
	}
	writeFile(t, path, task(testID, `, "pad": "`+strings.Repeat("x", MaxBytes)+`"`))
	if _, err := Open(casesDir, testID); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized TASK.json: %v", err)
	}
}

func TestOpenRejectsCaseJunctionAndEditingJunction(t *testing.T) {
	// The case folder itself is a junction to a real case elsewhere.
	elsewhere, _ := newCase(t, testID)
	casesDir := t.TempDir()
	junction(t, filepath.Join(casesDir, testID), filepath.Join(elsewhere, testID))
	if _, err := Open(casesDir, testID); !errors.Is(err, ErrUnsafe) {
		t.Errorf("case junction: %v", err)
	}
	// .editing is a junction to a folder outside the case.
	casesDir, caseDir := newCase(t, testID)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "owner.json"), `{"agent": "outside"}`)
	junction(t, filepath.Join(caseDir, ".editing"), outside)
	if _, err := Open(casesDir, testID); !errors.Is(err, ErrUnsafe) {
		t.Errorf(".editing junction: %v", err)
	}
	// A case folder that is a file.
	casesDir = t.TempDir()
	writeFile(t, filepath.Join(casesDir, testID), "not a folder")
	if _, err := Open(casesDir, testID); err == nil {
		t.Error("file opened as a case")
	}
}

func TestCreateReadReplaceRemove(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	if _, err := s.Read("owner.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read before .editing exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(caseDir, ".editing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Read created .editing")
	}
	if err := s.Create("owner.json", []byte(`{"agent": "A"}`)); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read("owner.json"); err != nil || string(got) != `{"agent": "A"}` {
		t.Fatalf("%q %v", got, err)
	}
	if err := s.Create("owner.json", []byte(`{"agent": "B"}`)); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second create: %v", err)
	}
	if got, _ := s.Read("owner.json"); string(got) != `{"agent": "A"}` {
		t.Fatalf("create overwrote: %q", got)
	}
	for i, text := range []string{`{"state": "active"}`, `{"state": "paused"}`} {
		if err := s.Replace("work-control.json", []byte(text)); err != nil {
			t.Fatal(i, err)
		}
		if got, _ := s.Read("work-control.json"); string(got) != text {
			t.Fatalf("replace %d: %q", i, got)
		}
	}
	if err := s.Remove("owner.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read("owner.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("after remove: %v", err)
	}
	if err := s.Remove("owner.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("second remove: %v", err)
	}
	if left := tempFiles(t, filepath.Join(caseDir, ".editing")); len(left) != 0 {
		t.Fatal("temporary files left", left)
	}
}

func TestOnlyEditingRecordNames(t *testing.T) {
	casesDir, _ := newCase(t, testID)
	s := open(t, casesDir)
	for _, name := range []string{"gate", "TASK.json", `..\TASK.json`, `owner.json\`, "OWNER.JSON", "owner.json:stream",
		"", ".", `sub\owner.json`, "owner.json "} {
		if _, err := s.Read(name); !errors.Is(err, ErrName) {
			t.Errorf("read %q: %v", name, err)
		}
		if err := s.Create(name, []byte("x")); !errors.Is(err, ErrName) {
			t.Errorf("create %q: %v", name, err)
		}
		if err := s.Remove(name); !errors.Is(err, ErrName) {
			t.Errorf("remove %q: %v", name, err)
		}
	}
}

func TestSizeLimitKeepsOriginal(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	exact := bytes.Repeat([]byte("x"), MaxBytes)
	if err := s.Replace("work-control.json", exact); err != nil {
		t.Fatal(err)
	}
	if err := s.Replace("work-control.json", append(exact, 'x')); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	if err := s.Create("owner.json", append(exact, 'x')); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	if got, err := s.Read("work-control.json"); err != nil || !bytes.Equal(got, exact) {
		t.Fatal("original changed", len(got), err)
	}
	if _, err := s.Read("owner.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("oversized create published", err)
	}
	writeFile(t, filepath.Join(caseDir, ".editing", "owner.json"), strings.Repeat("y", MaxBytes+1))
	if _, err := s.Read("owner.json"); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

func TestHardLinkAndSymlinkRejected(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	if err := s.Create("owner.json", []byte(`{"agent": "A"}`)); err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(caseDir, ".editing", "owner.json")
	other := filepath.Join(t.TempDir(), "other.json")
	if err := os.Link(owner, other); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read("owner.json"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("hard link read: %v", err)
	}
	if err := s.Remove("owner.json"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("hard link remove: %v", err)
	}
	if got, _ := os.ReadFile(other); string(got) != `{"agent": "A"}` {
		t.Error("linked data changed")
	}
	os.Remove(other)
	// A file symlink to a record outside the case (needs the symlink privilege).
	outside := filepath.Join(t.TempDir(), "outside.json")
	writeFile(t, outside, `{"state": "active"}`)
	control := filepath.Join(caseDir, ".editing", "work-control.json")
	if err := os.Symlink(outside, control); err != nil {
		t.Logf("symlink case skipped: %v", err)
		return
	}
	if _, err := s.Read("work-control.json"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("symlink read: %v", err)
	}
	if err := s.Remove("work-control.json"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("symlink remove: %v", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("symlink target removed")
	}
}

func TestReplaceRefusesLinkedRecordAndKeepsIt(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	if err := s.Replace("work-control.json", []byte("old")); err != nil {
		t.Fatal(err)
	}
	control := filepath.Join(caseDir, ".editing", "work-control.json")
	other := filepath.Join(t.TempDir(), "other.json")
	if err := os.Link(control, other); err != nil {
		t.Fatal(err)
	}
	if err := s.Replace("work-control.json", []byte("new")); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("replace of a hard-linked record: %v", err)
	}
	for _, p := range []string{control, other} {
		if got, _ := os.ReadFile(p); string(got) != "old" {
			t.Fatalf("%s changed: %q", p, got)
		}
	}
	if left := tempFiles(t, filepath.Join(caseDir, ".editing")); len(left) != 0 {
		t.Fatal("temporary files left", left)
	}
	os.Remove(other)
	if err := s.Replace("work-control.json", []byte("new")); err != nil {
		t.Fatal("replace after the link is gone:", err)
	}
}

func TestCloseWaitsForOperations(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s, err := Open(casesDir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create("owner.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	inside, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.WithLock(func() error {
			// Reads and writes work while the lock is held.
			if got, err := s.Read("owner.json"); err != nil || string(got) != "{}" {
				return fmt.Errorf("read in lock: %q %v", got, err)
			}
			if err := s.Replace("work-control.json", []byte("x")); err != nil {
				return err
			}
			close(inside)
			<-release
			return nil
		})
	}()
	<-inside
	if err := s.Close(); !errors.Is(err, ErrBusy) {
		t.Fatalf("close during WithLock: %v", err)
	}
	if got, err := s.Read("owner.json"); err != nil || string(got) != "{}" {
		t.Fatalf("store unusable after refused close: %q %v", got, err)
	}
	if err := os.Rename(filepath.Join(caseDir, ".editing"), filepath.Join(caseDir, ".moved")); err == nil {
		t.Fatal("pin released by a refused close")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal("second close:", err)
	}
	if err := s.WithLock(func() error { return nil }); !errors.Is(err, os.ErrClosed) {
		t.Fatal("lock after close:", err)
	}
}

func TestPinnedFoldersCannotBeSwapped(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	if err := s.Create("owner.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(caseDir, ".editing"), filepath.Join(caseDir, ".moved")); err == nil {
		t.Fatal(".editing was renamed while open")
	}
	if err := os.Rename(caseDir, caseDir+"-moved"); err == nil {
		t.Fatal("case folder was renamed while open")
	}
	s.Close()
	if _, err := s.Read("owner.json"); err == nil {
		t.Fatal("read after close")
	}
	if err := os.Rename(filepath.Join(caseDir, ".editing"), filepath.Join(caseDir, ".moved")); err != nil {
		t.Fatal("still pinned after Close:", err)
	}
}

func TestReplaceKeepsOriginalWhileHeldOpen(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	if err := s.Replace("work-control.json", []byte("old")); err != nil {
		t.Fatal(err)
	}
	// os.Open shares read/write but not delete, like Python's open: the rename must fail.
	held, err := os.Open(filepath.Join(caseDir, ".editing", "work-control.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Replace("work-control.json", []byte("new")); err == nil {
		t.Fatal("replaced a file held without delete sharing")
	}
	held.Close()
	if got, _ := s.Read("work-control.json"); string(got) != "old" {
		t.Fatalf("original changed: %q", got)
	}
	if left := tempFiles(t, filepath.Join(caseDir, ".editing")); len(left) != 0 {
		t.Fatal("temporary files left", left)
	}
	if err := s.Replace("work-control.json", []byte("new")); err != nil {
		t.Fatal(err)
	}
}

func TestWithLockIsExclusive(t *testing.T) {
	casesDir, _ := newCase(t, testID)
	a, b := open(t, casesDir), open(t, casesDir)
	ran := false
	err := a.WithLock(func() error {
		if err := b.WithLock(func() error { ran = true; return nil }); !errors.Is(err, ErrBusy) {
			t.Errorf("nested lock: %v", err)
		}
		return errors.New("inner")
	})
	if err == nil || err.Error() != "inner" || ran {
		t.Fatalf("WithLock: %v ran=%v", err, ran)
	}
	if err := b.WithLock(func() error { return nil }); err != nil {
		t.Fatal("lock not released:", err)
	}
}

// The Python hub locks the first byte of .editing\gate with msvcrt.locking. Both sides
// must exclude each other.
func TestWithLockExcludesPythonHub(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python not found")
	}
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	if err := s.WithLock(func() error { return nil }); err != nil { // creates .editing\gate
		t.Fatal(err)
	}
	gate := filepath.Join(caseDir, ".editing", "gate")
	script := `import msvcrt, sys
with open(sys.argv[1], "a+b") as f:
    f.seek(0)
    try:
        msvcrt.locking(f.fileno(), msvcrt.LK_NBLCK, 1)
    except OSError:
        print("busy", flush=True)
        sys.exit(0)
    print("locked", flush=True)
    sys.stdin.readline()
    f.seek(0)
    msvcrt.locking(f.fileno(), msvcrt.LK_UNLCK, 1)
`
	run := func() (*exec.Cmd, *bufio.Reader, func()) {
		cmd := exec.Command(python, "-I", "-c", script, gate)
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd, bufio.NewReader(out), func() { in.Close(); cmd.Wait() }
	}
	// Python holds the byte: Go waits briefly, then reports busy.
	_, out, done := run()
	if line, _ := out.ReadString('\n'); strings.TrimSpace(line) != "locked" {
		t.Fatal("python did not lock:", line)
	}
	if err := s.WithLock(func() error { return nil }); !errors.Is(err, ErrBusy) {
		t.Errorf("go while python holds: %v", err)
	}
	done()
	// Go holds the byte: Python's non-blocking lock fails.
	err = s.WithLock(func() error {
		_, out, done := run()
		defer done()
		if line, _ := out.ReadString('\n'); strings.TrimSpace(line) != "busy" {
			t.Errorf("python while go holds: %q", line)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCreateFromSeveralStoresPublishesOnce(t *testing.T) {
	casesDir, _ := newCase(t, testID)
	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			s, err := Open(casesDir, testID)
			if err != nil {
				errs <- err
				return
			}
			defer s.Close()
			errs <- s.Create("owner.json", []byte(fmt.Sprintf(`{"agent": "%d"}`, i)))
		}()
	}
	created, exists := 0, 0
	for i := 0; i < n; i++ {
		switch err := <-errs; {
		case err == nil:
			created++
		case errors.Is(err, fs.ErrExist):
			exists++
		default:
			t.Error(err)
		}
	}
	if created != 1 || exists != n-1 {
		t.Fatalf("created=%d exists=%d", created, exists)
	}
}

func TestAuditNamesAndOperations(t *testing.T) {
	casesDir, caseDir := newCase(t, testID)
	s := open(t, casesDir)
	recovery := "recovery-" + strings.Repeat("a", 32) + ".json"
	note := "reviews/" + strings.Repeat("b", 32) + "-" + strings.Repeat("c", 32) + ".json"
	copyName := "reviews/" + strings.Repeat("d", 32) + ".zip"
	for _, name := range []string{recovery, note} {
		if err := s.Create(name, []byte("{}")); err != nil {
			t.Fatal(name, err)
		}
		if err := s.Create(name, []byte("[]")); !errors.Is(err, fs.ErrExist) {
			t.Fatal(name, "overwritten:", err)
		}
		if err := s.Replace(name, []byte("[]")); !errors.Is(err, ErrName) {
			t.Fatal(name, "replaced:", err)
		}
		if err := s.Remove(name); !errors.Is(err, ErrName) {
			t.Fatal(name, "removed:", err)
		}
	}
	if err := s.Create("ROLES.json", []byte("{}")); !errors.Is(err, ErrName) {
		t.Fatal("ROLES.json created:", err)
	}
	if err := s.Replace("ROLES.json", []byte(`{"plan": 1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("ROLES.json"); !errors.Is(err, ErrName) {
		t.Fatal("ROLES.json removed:", err)
	}
	big := bytes.Repeat([]byte("z"), MaxBytes+10)
	if err := s.CreateStream(copyName, func(w io.Writer) error { _, err := w.Write(big); return err }); err != nil {
		t.Fatal(err)
	}
	f, err := s.OpenRecord(copyName)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, big) {
		t.Fatal("stream content")
	}
	failed := "reviews/" + strings.Repeat("e", 32) + ".zip"
	if err := s.CreateStream(failed, func(w io.Writer) error { return errors.New("stop") }); err == nil {
		t.Fatal("failed stream published")
	}
	for _, bad := range []string{"recovery-x.json", "reviews/../owner.json", "reviews/" + strings.Repeat("A", 32) + ".zip", "ROLES.JSON"} {
		if _, err := s.Read(bad); !errors.Is(err, ErrName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	names, err := s.List("reviews")
	if err != nil || len(names) != 2 || names[0] != note || names[1] != copyName {
		t.Fatalf("list: %v %v", names, err)
	}
	if left, _ := filepath.Glob(filepath.Join(caseDir, "reviews", ".*.tmp")); len(left) != 0 {
		t.Fatal("temporary files left", left)
	}
	if _, err := s.List("outputs"); !errors.Is(err, ErrName) {
		t.Fatal("listed another folder:", err)
	}
}

func TestSharedGate(t *testing.T) {
	cases, dir := newCase(t, testID)
	a, b := open(t, cases), open(t, cases)
	unexpected := func() error { t.Fatal("entered a conflicting gate"); return nil }
	if err := a.WithReadLock(unexpected); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	editing := filepath.Join(dir, ".editing")
	if _, err := os.Lstat(editing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected editing directory", err)
	}
	if err := os.Mkdir(editing, 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.WithReadLock(unexpected); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(editing, "gate")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected gate", err)
	}
	if err := a.WithLock(func() error {
		if err := b.WithReadLock(unexpected); !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.WithReadLock(func() error {
		if err := b.WithLock(unexpected); !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
		return b.WithReadLock(func() error { return nil })
	}); err != nil {
		t.Fatal(err)
	}
}
