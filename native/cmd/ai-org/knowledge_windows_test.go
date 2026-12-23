package main

import (
	"ai-org/native/internal/knowledge"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cliKnowledge = `{"id":"a","case":"k","kind":"result","title":"日本語😀","author":"test","body":"本文","source":"sample","sensitivity":"shareable"}`

func TestKnowledgeCLI(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "sample.json")
	write := func(text string) {
		t.Helper()
		if e := os.WriteFile(input, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	call := func(args ...string) string {
		t.Helper()
		var b bytes.Buffer
		if e := run(append([]string{"knowledge", "--store", root}, args...), &b); e != nil {
			t.Fatal(e)
		}
		return b.String()
	}
	write(cliKnowledge)
	if call("add", input) != "a\n" {
		t.Fatal("id")
	}
	if !strings.Contains(call("handoff", "k", "--for-sharing"), "日本語😀") {
		t.Fatal("handoff")
	}
	if !strings.Contains(call("handoff", "--for-sharing", "k"), "本文") {
		t.Fatal("option order")
	}
	second := strings.Replace(cliKnowledge, `"id":"a"`, `"id":"b","refs":["a"]`, 1)
	write("[" + cliKnowledge + "," + second + "]")
	for range 2 {
		if call("seed", input) != "Recorded 2 items\n" {
			t.Fatal("seed")
		}
	}
	dest := filepath.Join(root, "out")
	if call("export", dest) != "2\n" {
		t.Fatal("export")
	}
	saved, e := os.ReadFile(filepath.Join(dest, "b.md"))
	if e != nil || !bytes.Contains(saved, []byte("[[a]]")) {
		t.Fatal(e)
	}
	private := strings.ReplaceAll(strings.Replace(cliKnowledge, `"id":"a"`, `"id":"c"`, 1), "shareable", "private")
	write(private)
	call("add", input)
	var b bytes.Buffer
	if e = run([]string{"knowledge", "--store", root, "handoff", "k", "--for-sharing"}, &b); !errors.Is(e, knowledge.ErrPrivate) || b.Len() != 0 {
		t.Fatal("private output")
	}
}
func TestKnowledgeCLISeed(t *testing.T) {
	data := t.TempDir()
	root := filepath.Join(data, "data", "knowledge")
	if e := os.MkdirAll(root, 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("AI_ORG_DATA", data)
	input := filepath.Join(data, "seed.json")
	var b bytes.Buffer
	for _, v := range []string{"[]", "null", "[" + cliKnowledge + "," + cliKnowledge + "]", "[" + cliKnowledge + "," + strings.Replace(cliKnowledge, `"id":"a"`, `"id":"b","refs":["missing"]`, 1) + "]"} {
		if e := os.WriteFile(input, []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
		if e := run([]string{"knowledge", "seed", input}, &b); e == nil || b.Len() != 0 {
			t.Fatal("invalid seed")
		}
		if r, e := knowledge.Records(root); e != nil || len(r) != 0 {
			t.Fatal("partial")
		}
	}
	if e := os.WriteFile(input, []byte("["+cliKnowledge+"]"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := run([]string{"knowledge", "seed", input}, &b); e != nil || b.String() != "Recorded 1 items\n" {
		t.Fatal(e)
	}
	for _, args := range [][]string{{"knowledge", "--store", "", "seed", input}, {"knowledge", "--store", ".", "add", input}, {"knowledge", "handoff", "k", "--share"}, {"knowledge", "add", input, "x"}, {"knowledge", "export", "relative"}} {
		b.Reset()
		if e := run(args, &b); e == nil || b.Len() != 0 {
			t.Fatal("arguments")
		}
	}
}

func TestKnowledgeSeedResume(t *testing.T) {
	root := t.TempDir()
	if _, e := knowledge.Add(root, []byte(cliKnowledge)); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "records", "a.json")
	original, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	changed := strings.Replace(cliKnowledge, "本文", "差分", 1)
	next := strings.Replace(cliKnowledge, `"id":"a"`, `"id":"b","refs":["a"]`, 1)
	bad := strings.Replace(cliKnowledge, `"id":"a"`, `"id":"c","refs":["missing"]`, 1)
	if _, e = knowledge.Seed(root, []byte("["+changed+","+next+","+bad+"]")); e == nil {
		t.Fatal("accepted missing ref")
	}
	if _, e = os.Lstat(filepath.Join(root, "records", "b.json")); !os.IsNotExist(e) {
		t.Fatal("partial write", e)
	}
	for range 2 {
		n, e := knowledge.Seed(root, []byte("["+changed+","+next+"]"))
		if e != nil || n != 2 {
			t.Fatal(n, e)
		}
		saved, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(original, saved) {
			t.Fatal("changed original", e)
		}
	}
}
