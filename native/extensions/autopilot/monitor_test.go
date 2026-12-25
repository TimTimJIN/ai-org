package autopilot

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestMonitorScheduled(t *testing.T) {
	for _, mode := range []string{"ok", "invalid", "pre", "stop", "panic", "parent", "both", "final", "simulation"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			interval := time.Millisecond
			if mode == "invalid" {
				interval = 0
			}
			var active, entered atomic.Bool
			var count atomic.Int32
			failed := errors.New("sim")
			err := SimulateWhileEligible(ctx, interval, func() error {
				if !active.CompareAndSwap(false, true) {
					t.Error("overlap")
				}
				defer active.Store(false)
				count.Add(1)
				if mode == "pre" {
					return ErrBlocked
				}
				if entered.Load() {
					switch mode {
					case "stop", "both", "final":
						return ErrBlocked
					case "panic":
						panic("fixture")
					}
				}
				return nil
			}, func(c context.Context) error {
				entered.Store(true)
				switch mode {
				case "parent":
					cancel()
				case "stop", "both", "panic":
					<-c.Done()
					if ctx.Err() != nil {
						t.Fatal("timeout")
					}
				}
				if mode == "both" || mode == "simulation" {
					return failed
				}
				return nil
			})
			if (err == nil) != (mode == "ok") || entered.Load() != (mode != "invalid" && mode != "pre") || active.Load() {
				t.Fatal(err)
			}
			if mode == "both" && (!errors.Is(err, failed) || !errors.Is(err, ErrBlocked)) {
				t.Fatal(err)
			}
			if mode == "ok" && count.Load() < 2 {
				t.Fatal("final check")
			}
		})
	}
}
