package main

import "testing"

func TestEmbeddedDifference(t *testing.T) {
	for _, c := range []struct{ actual, want, reason string }{
		{"a\r\n", "a\r\n", ""}, {"a\n", "a\r\n", "改行形式"}, {"a\r\n", "a\n", "改行形式"},
		{"a\r\nb\n", "a\r\nb\r\n", "改行形式"}, {"a\n", "b\n", "内容"}, {"a", "a\n", "内容"},
	} {
		if got := embeddedDifference([]byte(c.actual), []byte(c.want)); got != c.reason {
			t.Fatalf("got %q want %q", got, c.reason)
		}
	}
}
