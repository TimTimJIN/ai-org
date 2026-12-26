package main

import (
	"io"
	"strings"
	"testing"
)

func TestProgressClean(t *testing.T) {
	id := "case-" + strings.Repeat("0a", 16)
	got := progressClean("a<b> " + id + `、C:\Users\name\x.txt と /home/name/y（sk-abcdefgh12）` + strings.Repeat("あ", 300))
	if strings.Contains(got, "name") || strings.Contains(got, id) || strings.Contains(got, "sk-") || !strings.HasPrefix(got, "a<b> ［案件］、［場所］ と ［場所］（［伏せ字］）") || !strings.HasSuffix(got, "あ") {
		t.Fatal(got)
	}
}

func TestProgressArguments(t *testing.T) {
	for _, args := range [][]string{{"progress", "x"}, {"progress", "--write"}} {
		if progressCommand(args, io.Discard) != errArguments {
			t.Fatal(args)
		}
	}
}
