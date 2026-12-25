package autopilot

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestStageScheduled(t *testing.T) {
	for _, tc := range []struct{ mode, trace string }{
		{"ok", "cprcpcul"}, {"invalid", ""}, {"deny", "cp"}, {"busy", "cpr"}, {"no-release", "cpr"}, {"cancel", "cprl"}, {"stop", "cprcl"}, {"revoked", "cprcpl"}, {"late-stop", "cprcpcl"}, {"late-cancel", "cprcpl"}, {"both", "cprcpcul"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			trace := ""
			id := "case-" + strings.Repeat("a", 32)
			if tc.mode == "invalid" {
				id = "bad"
			}
			send, free := errors.New("simulate"), errors.New("release")
			err := StageScheduled(ctx, id, "watch", 5, func() error {
				trace += "c"
				if (tc.mode == "stop" && trace == "cprc") || (tc.mode == "late-stop" && trace == "cprcpc") {
					return ErrBlocked
				}
				return nil
			},
				func() (func() error, error) {
					trace += "r"
					if tc.mode == "cancel" {
						cancel()
					}
					if tc.mode == "busy" {
						return nil, ErrBlocked
					}
					if tc.mode == "no-release" {
						return nil, nil
					}
					return func() error {
						trace += "l"
						if tc.mode == "both" {
							return free
						}
						return nil
					}, nil
				},
				func(i, m string, n int) bool {
					trace += "p"
					if tc.mode == "late-cancel" && trace == "cprcp" {
						cancel()
					}
					return i == id && m == "watch" && n == 5 && tc.mode != "deny" && !(tc.mode == "revoked" && trace == "cprcp")
				},
				func(context.Context, string, string, int) error {
					trace += "u"
					if tc.mode == "both" {
						return send
					}
					return nil
				})
			if trace != tc.trace || (err == nil) != (tc.mode == "ok") || tc.mode == "both" && (!errors.Is(err, free) || !errors.Is(err, send)) {
				t.Fatal(trace, err)
			}
		})
	}
}
