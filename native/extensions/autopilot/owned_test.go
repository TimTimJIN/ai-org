package autopilot

import "testing"

func TestScheduledGuard(t *testing.T) {
	for _, mode := range []string{"ok", "stop", "hold", "continuous", "busy", "acquire", "lost", "missing", "swapped", "release", "observe"} {
		t.Run(mode, func(t *testing.T) {
			locked := mode == "busy"
			owns := true
			calls, releases := 0, 0
			check, reserve := ScheduledGuard(func() (Controls, error) {
				if mode == "observe" {
					return Controls{}, ErrBlocked
				}
				if mode == "swapped" && locked {
					owns = false
				}
				return Controls{Stopped: mode == "stop", Held: mode == "hold", Continuous: mode == "continuous", Locked: locked}, nil
			}, func() (func() bool, func() bool, error) {
				calls++
				locked = mode != "missing"
				owns = mode != "lost"
				var e error
				if mode == "acquire" {
					e = ErrBlocked
				}
				return func() bool { return owns }, func() bool { releases++; return mode != "release" && owns }, e
			})
			release, err := reserve()
			success := mode == "ok" || mode == "release"
			if (err == nil) != success {
				t.Fatal(err)
			}
			if success {
				if check() != nil || (release() == nil) != (mode == "ok") || release() == nil {
					t.Fatal("release")
				}
			}
			if _, err = reserve(); err == nil || check() == nil {
				t.Fatal("reused")
			}
			want := calls
			if mode == "acquire" {
				want = 0
			}
			if releases != want || calls > 1 {
				t.Fatal(releases, calls)
			}
		})
	}
}
