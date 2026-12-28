package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChatRelayRoute(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AI_ORG_DATA", root)
	t.Setenv("CHAT_RELAY_DATA", "")
	verify := func(want string, args ...string) {
		t.Helper()
		got := ""
		err := chatRelayCommand(args, func(data string) error { got = data; return nil })
		if got != want || (err == nil) != (want != "") {
			t.Fatal(got, err)
		}
	}
	verify(filepath.Join(root, "data"))
	verify("", "extra")
	own := filepath.Join(root, "別")
	t.Setenv("CHAT_RELAY_DATA", own)
	verify(own)
	t.Setenv("CHAT_RELAY_DATA", "relative")
	verify("")
	t.Setenv("CHAT_RELAY_DATA", "")
	t.Setenv("AI_ORG_DATA", filepath.Join(root, "missing"))
	verify("")
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal("the route wrote files", entries, err)
	}
}
