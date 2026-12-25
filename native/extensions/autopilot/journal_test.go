package autopilot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestJournalScheduled(t *testing.T) {
	boom := errors.New("boom")
	endErr, holdErr := errors.New("end"), errors.New("hold")
	for _, x := range []struct {
		name, trace string // b begin, s simulate, E end ok, e end failed, h hold
		want        []error
	}{
		{"ok", "bsE", nil},
		{"stopped", "", []error{boom}},
		{"cancelled", "", []error{context.Canceled}},
		{"cancel-in-check", "", []error{context.Canceled}},
		{"begin-error", "bh", []error{boom}},
		{"stopped-after-begin", "bhe", []error{boom}},
		{"cancel-in-begin", "bhe", []error{context.Canceled}},
		{"simulate-error", "bshe", []error{boom}},
		{"cancel-in-simulate", "bshe", []error{context.Canceled}},
		{"expired", "bshe", []error{context.DeadlineExceeded}},
		{"stopped-at-end", "bshe", []error{boom}},
		{"end-error", "bsEh", []error{endErr}},
		{"all-errors", "bshe", []error{boom, endErr, holdErr}},
	} {
		t.Run(x.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if x.name == "cancelled" {
				cancel()
			}
			budget := time.Minute
			if x.name == "expired" {
				budget = 30 * time.Millisecond
			}
			trace, checks := "", 0
			err := JournalScheduled(ctx, budget, func() error {
				trace += "b"
				if x.name == "cancel-in-begin" {
					cancel()
				}
				if x.name == "begin-error" {
					return boom
				}
				return nil
			}, func() error {
				checks++
				if x.name == "cancel-in-check" {
					cancel()
				}
				if n := map[string]int{"stopped": 1, "stopped-after-begin": 2, "stopped-at-end": 3}[x.name]; n == checks {
					return boom
				}
				return nil
			}, func(c context.Context) error {
				trace += "s"
				switch x.name {
				case "simulate-error", "all-errors":
					return boom
				case "cancel-in-simulate":
					cancel()
				case "expired":
					<-c.Done()
				}
				return nil
			}, func(ok bool, d time.Duration) error {
				if d < 0 { // Zero is within the clock resolution.
					t.Error("duration", d)
				}
				trace += map[bool]string{true: "E", false: "e"}[ok]
				if x.name == "end-error" || x.name == "all-errors" {
					return endErr
				}
				return nil
			}, func() error {
				trace += "h"
				if x.name == "all-errors" {
					return holdErr
				}
				return nil
			})
			if trace != x.trace || (err == nil) != (x.want == nil) {
				t.Fatal(trace, err)
			}
			for _, e := range x.want {
				if !errors.Is(err, e) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestJournalPanic(t *testing.T) {
	for at, want := range map[string]string{"b": "bh", "s": "bshe", "E": "bsEh", "h": "bshe"} {
		trace := ""
		step := func(s string) {
			trace += s
			if s == at {
				panic(at)
			}
		}
		func() {
			defer func() {
				if r := recover(); r != at {
					t.Fatal(at, r)
				}
			}()
			_ = JournalScheduled(context.Background(), time.Minute, func() error { step("b"); return nil }, func() error { return nil },
				func(context.Context) error {
					step("s")
					if at == "h" {
						return ErrBlocked
					}
					return nil
				},
				func(ok bool, _ time.Duration) error { step(map[bool]string{true: "E", false: "e"}[ok]); return nil }, func() error { step("h"); return nil })
		}()
		if trace != want {
			t.Fatal(at, trace)
		}
	}
}

func TestJournalInputs(t *testing.T) {
	called := ""
	f := func() error { called += "x"; return nil }
	sim := func(context.Context) error { return f() }
	end := func(bool, time.Duration) error { return f() }
	for i, e := range []error{
		JournalScheduled(nil, time.Second, f, f, sim, end, f), //nolint:staticcheck
		JournalScheduled(context.Background(), time.Second, nil, f, sim, end, f),
		JournalScheduled(context.Background(), time.Second, f, nil, sim, end, f),
		JournalScheduled(context.Background(), time.Second, f, f, nil, end, f),
		JournalScheduled(context.Background(), time.Second, f, f, sim, nil, f),
		JournalScheduled(context.Background(), time.Second, f, f, sim, end, nil),
		JournalScheduled(context.Background(), 0, f, f, sim, end, f),
		JournalScheduled(context.Background(), 4*time.Hour+RelaySlack+1, f, f, sim, end, f),
	} {
		if e != ErrBlocked || strings.Contains(called, "x") {
			t.Fatal(i, e, called)
		}
	}
}
