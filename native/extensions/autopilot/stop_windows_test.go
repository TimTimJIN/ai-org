package autopilot

import (
	"ai-org/native/extensions/dev"
	"context"
	"errors"
	"os"
	"testing"
)

func TestUnconfirmedProbeKeepsWorkspace(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		calls := 0
		var saved string
		_, err := diagnose(context.Background(), true, func(_ context.Context, side, dir string, _ []string, _ string) ([]byte, error) {
			calls++
			if calls == failAt {
				saved = dir
				return nil, dev.ErrStopUnconfirmed
			}
			return []byte("ok"), nil
		})
		if calls != failAt || !errors.Is(err, dev.ErrStopUnconfirmed) {
			t.Fatal(err, calls)
		}
		if _, err = os.Stat(saved); err != nil {
			t.Fatal(err)
		}
		// Only our isolated synthetic probe exists here; no real child was started.
		if err = os.RemoveAll(saved); err != nil {
			t.Fatal(err)
		}
	}
}
