package mcp

import (
	"context"
	"errors"
	"time"
)

var errIdle = errors.New("no pending research")

func singleStep(step WorkerStep, err error) (WorkerStep, error) {
	if err == errIdle {
		return WorkerStep{}, ErrUnavailable
	}
	return step, err
}

// ServeFixtures drains synthetic research serially until cancellation or
// infrastructure failure. The caller owns the goroutine and wake channel.
// Wake signals may coalesce. A closed channel leaves polling enabled.
func (w ResearchWorker) ServeFixtures(ctx context.Context, report FixtureReport, wake <-chan struct{}, idle time.Duration) error {
	if idle <= 0 || report == nil {
		return ErrOperation
	}
	for ctx.Err() == nil {
		_, err := w.runFixture(ctx, nil, report)
		switch err {
		case nil:
			continue
		case errIdle:
			timer := time.NewTimer(idle)
			select {
			case <-ctx.Done():
			case _, ok := <-wake:
				if !ok {
					wake = nil
				}
			case <-timer.C:
			}
			timer.Stop()
		default:
			return err
		}
	}
	return ctx.Err()
}
