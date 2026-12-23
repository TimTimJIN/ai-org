package mcp

import (
	"context"
	"testing"
	"time"
)

func TestServeFixtures(t *testing.T) {
	for _, mode := range []string{"signal", "timer"} {
		t.Run(mode, func(t *testing.T) {
			w, a, id := reportFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			wake := make(chan struct{})
			idle := time.Hour
			if mode == "timer" {
				close(wake)
				idle = 25 * time.Millisecond
			}
			calls := make(chan string, 4)
			done := make(chan error, 1)
			go func() {
				done <- w.ServeFixtures(ctx, func(c context.Context, s string, check func() error) ([]byte, error) {
					calls <- s
					return syntheticReport(c, s, check)
				}, wake, idle)
			}()
			defer func() {
				cancel()
				if err := <-done; err != context.Canceled {
					t.Error(err)
				}
			}()
			for i := 0; i < 2; i++ {
				select {
				case got := <-calls:
					if got != a.Task {
						t.Fatal(got)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if mode == "signal" {
					select {
					case wake <- struct{}{}:
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				waitCompleted(t, ctx, w, id)
				if i == 0 {
					job, err := w.Queue.Request(ctx, researcher, "one", a)
					if err != nil || job.ID != id {
						t.Fatal(job, err)
					}
					a.Key = "another"
					a.Task = "second"
					job, err = w.Queue.Request(ctx, researcher, "one", a)
					if err != nil {
						t.Fatal(err)
					}
					id = job.ID
					if mode == "signal" {
						select {
						case wake <- struct{}{}:
						case <-ctx.Done():
							t.Fatal(ctx.Err())
						}
					}
				}
			}
		})
	}
}

func TestServeFixturesRestart(t *testing.T) {
	w, _, id := reportFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := w.ServeFixtures(ctx, syntheticReport, nil, time.Hour); e != context.Canceled {
		t.Fatal(e)
	}
	if e := w.ServeFixtures(context.Background(), syntheticReport, nil, 0); e != ErrOperation {
		t.Fatal(e)
	}
	if r, e := w.RunReportFixture(context.Background(), syntheticReport); e != nil || r != (WorkerStep{id, "completed"}) {
		t.Fatal(r, e)
	}
	if _, e := w.RunReportFixture(context.Background(), syntheticReport); e != ErrUnavailable {
		t.Fatal(e)
	}
}

func waitCompleted(t *testing.T, ctx context.Context, w ResearchWorker, id string) {
	t.Helper()
	for ctx.Err() == nil {
		e := withDB(w.Queue.Service.DB.Path, readOnly, func(db connection) error {
			_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='completed'", id)
			return e
		})
		if e == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(ctx.Err())
}
