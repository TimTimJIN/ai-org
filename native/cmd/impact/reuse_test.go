package main

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The standard Go test runner tracks Getenv when deciding cache eligibility.
func TestCacheWindow(t *testing.T) {
	if value := os.Getenv(windowKey); value != "" {
		if n, err := strconv.ParseInt(value, 10, 64); err != nil || n < 0 {
			t.Fatal("invalid cache window")
		}
	}
	if cacheWindow(time.Unix(899, 999999999)) != "0" || cacheWindow(time.Unix(900, 0)) != "1" {
		t.Fatal("boundary")
	}
}
func TestCachePolicy(t *testing.T) {
	if !cacheEligible("\n", nil) || cacheEligible("-run=X", nil) || cacheEligible("", os.ErrInvalid) {
		t.Fatal("flags")
	}
	var calls []string
	record := func(args []string) bool { calls = append(calls, strings.Join(args, " ")); return true }
	if !exercise([]string{module, reusable, "other"}, true, reusable, record) || !slices.Equal(calls, []string{
		"test -count=1 -timeout=5m " + reusable,
		"test -count=1 -timeout=5m " + module + " other",
		"test -timeout=5m " + reusable,
	}) {
		t.Fatal(calls)
	}
}
