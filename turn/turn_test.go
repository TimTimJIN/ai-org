package turn

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sample(t *testing.T) Config {
	return Config{t.TempDir(), t.TempDir(), "case-" + strings.Repeat("a", 32), "case-" + strings.Repeat("b", 32), "12345678-1234-4123-8123-123456789abc", "abcdef12-1234-4123-8123-123456789abc", []Schedule{{"next-1", "*/5 * * * *"}, {"next-2", "2-59/5 * * * *"}}}
}
func seed(t *testing.T, c Config) string {
	path := filepath.Join(c.dir(), "queue.json")
	var rows []row
	for i, id := range []int{1, 1, 2, 3, 4, 5} {
		rows = append(rows, row{
			"item": fmt.Sprint(i), "state": "ready", "case": fmt.Sprintf("case-%032x", id),
			"area": []string{"a", "b", "a", "b", "c", "d"}[i], "note": "日本語<&>",
		})
	}
	put(t, path, rows)
	return path
}
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return string(b)
}
func TestConcurrent(t *testing.T) {
	c := sample(t)
	seed(t, c)
	start := make(chan struct{})
	results := make(chan string, 20)
	for i := range 20 {
		go func() {
			<-start
			out, _ := Run(c, time.Unix(1000, 0), []string{"begin", fmt.Sprint(i)})
			results <- out
		}()
	}
	close(start)
	seen := map[any]bool{}
	n := 0
	for range 20 {
		s := <-results
		if strings.HasPrefix(s, "REST ") {
			continue
		}
		if !strings.HasPrefix(s, "GO ") {
			t.Errorf("%s", s)
			continue
		}
		r := parsed(t, s[3:]).(map[string]any)
		for _, k := range []string{"case", "area"} {
			if seen[r[k]] {
				t.Error("duplicate", k)
			}
			seen[r[k]] = true
		}
		n++
	}
	if n != 3 || len(parsed(t, read(t, filepath.Join(c.dir(), "turn.json"))).([]any)) != 3 {
		t.Fatal(n)
	}
}

func TestFormat(t *testing.T) {
	c := sample(t)
	p := seed(t, c)
	if s, code := Run(c, time.Unix(0, 0), []string{"begin", "a"}); code != 0 {
		t.Fatal(s)
	}
	data := read(t, p)
	if !strings.HasPrefix(data, "[\n {\n  ") || !strings.HasSuffix(data, "]\n") || !strings.Contains(data, "日本語<&>") {
		t.Fatal(data)
	}
}

func TestPauseAndFailures(t *testing.T) {
	c := sample(t)
	q := seed(t, c)
	now := time.Unix(0, 0)
	s, code := Run(c, now, []string{"pause"})
	if code != 0 || s != "PAUSED "+now.Format("15:04:05")+" []\n" || !strings.Contains(read(t, c.lease()), "PAUSED") {
		t.Fatal(s)
	}
	f := disk()
	f.lstat = func(p string) (os.FileInfo, error) {
		if p == c.stop(c.RootCase) {
			return nil, os.ErrPermission
		}
		return os.Lstat(p)
	}
	args := []string{"begin", "a"}
	before := read(t, q)
	s, _ = f.run(c, now, args)
	if !strings.HasPrefix(s, "PAUSE ") || !strings.Contains(s, filepath.ToSlash(c.stop(c.RootCase))) {
		t.Fatal(s)
	}
	f = disk()
	f.sleep = func(time.Duration) {}
	f.rename = func(src, dst string) error { return os.ErrPermission }
	s, _ = f.run(c, now, args)
	if !strings.HasSuffix(s, "PAUSED beat failed\n") {
		t.Fatal(s)
	}
	turns := filepath.Join(c.dir(), "turn.json")
	put(t, turns, "[]")
	f.rename = func(src, dst string) error {
		if dst == turns {
			return os.ErrPermission
		}
		return os.Rename(src, dst)
	}
	if s, code = f.run(c, now, args); code != 1 || read(t, q) != before || read(t, turns) != "[]" {
		t.Fatal(s)
	}
	if s, code = Run(c, now, args); code != 0 {
		t.Fatal(s)
	}
	before = read(t, turns)
	must(t, os.Mkdir(filepath.Join(c.dir(), "runlog.jsonl"), 0700))
	if s, code = Run(c, now, []string{"end", "a", "要約"}); code != 1 || read(t, turns) != before {
		t.Fatal(s)
	}
}

func TestReplaceWaitsForReader(t *testing.T) {
	p := filepath.Join(t.TempDir(), "queue.json")
	put(t, p, "1")
	h, err := os.Open(p)
	must(t, err)
	defer h.Close()
	f, waits := disk(), 0
	f.sleep = func(time.Duration) { waits++ }
	if f.save("", nil, change{p, 2}) == nil || waits != 39 || read(t, p) != "1" {
		t.Fatal("a reader that stays must be reported", waits)
	}
	waits = 0
	f.sleep = func(time.Duration) {
		if waits++; waits == 3 {
			h.Close()
		}
	}
	must(t, f.save("", nil, change{p, 2}))
	if waits != 3 || strings.TrimSpace(read(t, p)) != "2" {
		t.Fatal(waits, read(t, p))
	}
	waits = 0
	if f.replace(p+".none", p) == nil || waits != 0 {
		t.Fatal("other errors must not wait", waits)
	}
}

func TestConfig(t *testing.T) {
	c := sample(t)
	p := filepath.Join(t.TempDir(), "config.json")
	put(t, p, c)
	if got, err := LoadConfig(p); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatal(got, err)
	}
	valid := read(t, p)
	for _, s := range []string{"{}", "null", valid + "{}", strings.Replace(valid, "data", "DATA", 1), strings.Replace(valid, "{", `{"extra":1,`, 1), strings.Replace(valid, "{", `{"thread":null,`, 1), strings.Replace(valid, c.ChildCase, "case-ABC", 1), strings.Replace(valid, c.CodexHold, "x", 1),
		strings.Replace(valid, "next-2", "next-1", 1), strings.Replace(valid, "next-2", "Next 2", 1), strings.Replace(valid, "2-59/5 *", "2-59/5\\n*", 1), strings.Replace(valid, "\"cron\"", "\"when\"", 1), strings.Replace(valid, "\"schedules\":", "\"schedules\": [], \"x\":", 1)} {
		put(t, p, s)
		if _, err := LoadConfig(p); err == nil {
			t.Error(s)
		}
	}
	c.Local = "relative"
	if _, code := Run(c, time.Time{}, []string{"begin", "a"}); code != 1 || disk().exists(c.dir()) {
		t.Fatal("relative")
	}
}

func TestInvalidQueue(t *testing.T) {
	c := sample(t)
	p := filepath.Join(c.dir(), "queue.json")
	for _, s := range []string{"null", "[null]", `[{"item":"A","state":"ready","case":"../outside"}]`} {
		put(t, p, s)
		if _, code := Run(c, time.Time{}, []string{"begin", "a"}); code != 1 || read(t, p) != s || disk().exists(c.lease()) {
			t.Fatal(s)
		}
	}
}

// TestHolder is run as another process by TestLockOutlivesAge.
func TestHolder(t *testing.T) {
	path := os.Getenv("TURN_TEST_LOCK")
	if path == "" {
		t.Skip("helper")
	}
	h, err := guard(path)
	must(t, err)
	defer h.Close()
	fmt.Println("held")
	time.Sleep(time.Minute)
}

// However long the holder is stuck, nobody else gets in; when it dies, the next one does.
func TestLockOutlivesAge(t *testing.T) {
	c := sample(t)
	q := seed(t, c)
	path := filepath.Join(c.dir(), "turn.break")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHolder$", "-test.v")
	cmd.Env = append(os.Environ(), "TURN_TEST_LOCK="+path)
	pipe, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	defer cmd.Process.Kill()
	lines := bufio.NewScanner(pipe)
	for lines.Scan() && lines.Text() != "held" {
	}
	old := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(path, old, old))
	before := read(t, q)
	f := disk()
	waits := 0
	f.sleep = func(time.Duration) { waits++ }
	args := []string{"begin", "a"}
	if s, code := f.run(c, time.Unix(1000, 0), args); code != 1 || s != "WAIT 順番表が使用中\n" || waits != 50 {
		t.Fatal(s, waits)
	}
	put(t, filepath.Join(c.dir(), "rest.json"), `{"next-2":{"kind":"busy","until":1}}`)
	if s, _ := f.run(c, time.Unix(1000, 0), args); s != "WAIT 順番表が使用中\n" {
		t.Fatal(s)
	}
	args = append(args, "next-2")
	if s, _ := f.run(c, time.Unix(1000, 0), args); s != "CRON next-2 2-59/5 * * * *\nWAIT 順番表が使用中\n" {
		t.Fatal(s)
	}
	if read(t, q) != before || f.exists(c.lease()) {
		t.Fatal("changed without the lock")
	}
	must(t, cmd.Process.Kill())
	cmd.Wait()
	if s, code := Run(c, time.Unix(1000, 0), args); code != 0 || !strings.HasPrefix(s, "CRON next-2 2-59/5 * * * *\nGO ") {
		t.Fatal(s)
	}
}

func TestParse(t *testing.T) {
	zone := time.FixedZone("", 9*3600)
	for s, want := range map[string]string{
		"2026-12-26T14:00":              "2026-12-26T05:00:00Z",
		"2026-12-26 14:00":              "2026-12-26T05:00:00Z",
		"2026-12-26":                    "2026-12-25T15:00:00Z",
		"2026-12-26T14:00Z":             "2026-12-26T14:00:00Z",
		"2026-12-26T14:00+01:00":        "2026-12-26T13:00:00Z",
		"2026-12-26 14:00:05":           "2026-12-26T05:00:05Z",
		"2026-12-26T14:00:05.250":       "2026-12-26T05:00:05.25Z",
		"2026-12-26T14:00:05.250+00:00": "2026-12-26T14:00:05.25Z",
		"soon":                          "",
		"2026-12-26T":                   "",
		"2026-13-26T14:00":              "",
	} {
		got := ""
		if v, err := parse(s, zone); err == nil {
			got = v.UTC().Format(time.RFC3339Nano)
		}
		if got != want {
			t.Errorf("%s: %q want %q", s, got, want)
		}
	}
}

// A broken rest.json stops the end before anything is written.
func TestBrokenRest(t *testing.T) {
	c := sample(t)
	seed(t, c)
	now := time.Unix(1000, 0)
	if s, code := Run(c, now, []string{"begin", "a"}); code != 0 {
		t.Fatal(s)
	}
	put(t, filepath.Join(c.dir(), "rest.json"), "{")
	before := read(t, filepath.Join(c.dir(), "turn.json"))
	s, code := Run(c, now, []string{"end", "a", "失敗：x"})
	if code != 1 || read(t, filepath.Join(c.dir(), "turn.json")) != before || disk().exists(filepath.Join(c.dir(), "fails.json")) || disk().exists(filepath.Join(c.dir(), "runlog.jsonl")) {
		t.Fatal(s)
	}
}

// Records of a wrong form are refused, and a resume that fails leaves the stop in place.
func TestBrokenRecords(t *testing.T) {
	c := sample(t)
	q := seed(t, c)
	before := read(t, q)
	fails, rest := filepath.Join(c.dir(), "fails.json"), filepath.Join(c.dir(), "rest.json")
	for _, s := range []string{"null", "{}", "[1]", `{"runs":[],"stop":""}`, `{"runs":null,"stop":"","paused":[]}`} {
		put(t, fails, s)
		for _, args := range [][]string{{"begin", "a"}, {"paused", "a"}} {
			if _, code := Run(c, time.Unix(0, 0), args); code != 1 || read(t, fails) != s || read(t, q) != before {
				t.Error(s, args)
			}
		}
	}
	stopped := `{"runs":[],"stop":"x / y","paused":["next-1"]}`
	put(t, fails, stopped)
	for _, s := range []string{"null", "[]", `{"next-1":1}`} {
		put(t, rest, s)
		for _, args := range [][]string{{"begin", "a"}, {"cron", "a"}} {
			if _, code := Run(c, time.Unix(0, 0), args); code != 1 || read(t, rest) != s || read(t, fails) != stopped {
				t.Error(s, args)
			}
		}
	}
	put(t, rest, "{}")
	put(t, filepath.Join(c.dir(), "usage.json"), "{")
	if _, code := Run(c, time.Unix(0, 0), []string{"begin", "a"}); code != 1 || read(t, fails) != stopped || read(t, q) != before {
		t.Error("resumed although the command failed")
	}
}
