package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"
)

// One disposable test process repeatedly acquires, checkpoints and releases.
// The sample captures the same process throughout, not a series of fresh PIDs.
func TestContinuousSoak(t *testing.T) {
	n := 12
	if v := os.Getenv("AI_ORG_SOAK_ROUNDS"); v != "" {
		count, err := strconv.Atoi(v)
		if err != nil || count < 1 {
			t.Fatal("invalid sample count")
		}
		n = count
	}
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	start := time.Now()
	sample := func(completed int) {
		data, err := json.Marshal(struct {
			Completed int
			Millis    int64
			Resources processSample
		}{completed, time.Since(start).Milliseconds(), sampleSelf(t)})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("soak-sample %s", data)
	}
	ctx := context.Background()
	const id = "case-1234567890abcdef1234567890abcdef"
	lock := "continuous-" + id + ".lock"
	sample(0)
	completed := 0
	worker := Continuous{Root: root, Case: id}
	worker.Run = func(_ context.Context, step string) error {
		if step != fmt.Sprintf("sample-%d", completed+1) || !present(root, lock) {
			return errors.New("unexpected step or lost lock")
		}
		record := Board{Owner: "fixture", Revision: completed + 1, Items: []Work{{ID: "fixture", Priority: completed + 1}}}
		if err := SaveBoard(dir, record.Owner, record); err != nil {
			return err
		}
		completed++
		return nil
	}
	for i := 1; i <= n; i++ {
		worker.Next = func(context.Context) (string, error) {
			if completed == i {
				return "", nil
			}
			return fmt.Sprintf("sample-%d", i), nil
		}
		if err := worker.Drain(ctx); err != nil || completed != i || present(root, lock) {
			t.Fatal("cycle", i, err)
		}
		if i%max(1, n/40) == 0 || i == n {
			sample(i)
		}
	}
	// Stop while selecting. A second invocation must not enter the selector.
	probes := 0
	worker.Next = func(context.Context) (string, error) {
		probes++
		return "unexpected", root.WriteFile("STOP", nil, 0600)
	}
	stopped := time.Now()
	for range 2 {
		if !errors.Is(worker.Drain(ctx), ErrBlocked) {
			t.Fatal("stop ignored")
		}
	}
	elapsed := time.Since(stopped)
	if completed != n || probes != 1 || !present(root, "STOP") || present(root, lock) {
		t.Fatal("invalid stop")
	}
	for i := 1; i <= n; i++ {
		b, e := LoadBoard(dir, i)
		if e != nil || b.Owner != "fixture" || b.Revision != i || len(b.Items) != 1 || b.Items[0].ID != "fixture" || b.Items[0].Priority != i {
			t.Fatal("checkpoint", i, e)
		}
	}
	t.Logf("soak-verified %d stop-and-retry-micros %d", completed, elapsed.Microseconds())
}
