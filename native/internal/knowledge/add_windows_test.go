package knowledge

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sample(id, extra string) []byte {
	return []byte(fmt.Sprintf(`{"id":"%s","case":"one","kind":"result","title":"日本語😀","body":"確認","author":"test","source":"local"%s}`, id, extra))
}

func TestKnowledgePersistence(t *testing.T) {
	root := t.TempDir()
	if a, e := Records(root); e != nil || len(a) != 0 {
		t.Fatal(e)
	}
	a, e := Add(root, sample("first", `,"trust":"approved","status":"approved"`))
	if e != nil || a.text("trust") != "unverified" || a.text("status") != "recorded" || a.sensitivity() != "private" {
		t.Fatal(e)
	}
	if _, e = Add(root, sample("second", `,"supersedes":"first","refs":["first"]`)); e != nil {
		t.Fatal(e)
	}
	for i, raw := range [][]byte{
		sample("first", ""), sample("third", `,"supersedes":"first"`), sample("x", `,"refs":["missing"]`),
		[]byte(strings.Replace(string(sample("x", `,"refs":["first"]`)), "one", "other", 1)),
		[]byte(strings.Replace(string(sample("x", `,"supersedes":"second"`)), "result", "direction", 1)),
		sample("con", ""), sample("x", `,"padding":"`+strings.Repeat("x", 11800)+`"`),
	} {
		if _, e = Add(root, raw); e == nil {
			t.Fatal("unexpected write", i)
		}
	}
	all, e := Records(root)
	if e != nil || len(all) != 2 || all[1].text("supersedes") != "first" {
		t.Fatal(e, len(all))
	}
	if _, e = Handoff(all, "one", "now", true); e != ErrPrivate {
		t.Fatal(e)
	}
}

func TestKnowledgeConcurrent(t *testing.T) {
	for _, correction := range []bool{false, true} {
		root := t.TempDir()
		if _, e := Add(root, sample("start", "")); e != nil {
			t.Fatal(e)
		}
		done := make(chan error, 8)
		for i := range 8 {
			go func() {
				raw := sample("same", "")
				if correction {
					raw = sample(fmt.Sprintf("answer-%d", i), `,"supersedes":"start"`)
				}
				_, e := Add(root, raw)
				done <- e
			}()
		}
		n := 0
		for range 8 {
			if <-done == nil {
				n++
			}
		}
		if all, e := Records(root); n != 1 || len(all) != 2 || e != nil {
			t.Fatal(n, len(all), e)
		}
	}
}

func TestKnowledgeStorageBoundary(t *testing.T) {
	for _, mode := range []string{"mismatch", "hardlink", "redirect", "gate"} {
		t.Run(mode, func(t *testing.T) {
			root, out := t.TempDir(), t.TempDir()
			dir := filepath.Join(root, "records")
			if mode == "redirect" {
				if e := os.Symlink(out, dir); e != nil {
					t.Skip(e)
				}
			} else {
				if e := os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				file := filepath.Join(out, "old.json")
				if e := os.WriteFile(file, sample("old", ""), 0600); e != nil {
					t.Fatal(e)
				}
				switch mode {
				case "mismatch":
					if e := os.WriteFile(filepath.Join(dir, "bad.json"), sample("old", ""), 0600); e != nil {
						t.Fatal(e)
					}
				case "hardlink":
					if e := os.Link(file, filepath.Join(dir, "old.json")); e != nil {
						t.Fatal(e)
					}
				case "gate":
					if e := os.Link(file, filepath.Join(dir, ".knowledge-lock")); e != nil {
						t.Fatal(e)
					}
				}
			}
			if _, e := Add(root, sample("new", "")); e == nil {
				t.Fatal("accepted")
			}
			if _, e := os.Stat(filepath.Join(dir, "new.json")); !os.IsNotExist(e) {
				t.Fatal("published")
			}
		})
	}
}
func TestKnowledgeProcess(t *testing.T) {
	if path := os.Getenv("AI_ORG_KNOWLEDGE_TEST"); path != "" {
		if !filepath.IsAbs(path) || filepath.Dir(filepath.Dir(path)) != filepath.Clean(os.TempDir()) {
			t.Fatal("test root")
		}
		if _, e := Add(path, sample(os.Getenv("AI_ORG_KNOWLEDGE_NAME"), `,"supersedes":"first"`)); e != nil {
			os.Exit(45)
		}
		return
	}
	root := t.TempDir()
	if _, e := Add(root, sample("first", "")); e != nil {
		t.Fatal(e)
	}
	results := make(chan int, 4)
	for i := range 4 {
		go func() {
			cmd := exec.Command(os.Args[0], "-test.run=^TestKnowledgeProcess$")
			cmd.Env = append(os.Environ(), "AI_ORG_KNOWLEDGE_TEST="+root, fmt.Sprintf("AI_ORG_KNOWLEDGE_NAME=child%d", i))
			e := cmd.Run()
			if e != nil && cmd.ProcessState == nil {
				results <- -1
				return
			}
			results <- cmd.ProcessState.ExitCode()
		}()
	}
	count := 0
	for range 4 {
		switch n := <-results; n {
		case 0:
			count++
		case 45:
		default:
			t.Error(n)
		}
	}
	if all, e := Records(root); e != nil || len(all) != 2 || count != 1 {
		t.Fatal(len(all), count, e)
	}
}
