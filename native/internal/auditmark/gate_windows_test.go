package auditmark

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestGateFor(t *testing.T) {
	g := GateFor("C:/DB/state")
	if g != GateFor("c:/db/tmp/../STATE") {
		t.Fatal("同じパスです")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if release, err := g.Acquire(ctx); release != nil || err != context.Canceled {
		t.Fatal(err)
	}
	release, err := g.Acquire(t.Context())
	check(t, err)
	defer release()
	other, err := GateFor("C:/DB/other").Acquire(t.Context())
	check(t, err)
	other()
}

func TestQueue(t *testing.T) {
	for _, cancelIndex := range []int{-1, 0, 15, 31} {
		synctest.Test(t, func(t *testing.T) {
			var g Gate
			release, err := g.Acquire(t.Context())
			check(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			order := make(chan int, 32)
			next := make(chan struct{})
			for i := range 32 {
				go func() {
					c := t.Context()
					if i == cancelIndex {
						c = ctx
					}
					done, err := g.Acquire(c)
					if i == cancelIndex {
						if err != context.Canceled || done != nil {
							t.Error(i, err)
						}
						return
					}
					if err != nil {
						t.Error(err)
						return
					}
					order <- i
					<-next
					done()
					done()
				}()
				synctest.Wait()
			}
			cancel()
			synctest.Wait()
			if len(order) != 0 {
				t.Fatal("同時に通過しました")
			}
			release()
			release()
			for i := range 32 {
				if i == cancelIndex {
					continue
				}
				synctest.Wait()
				if len(order) != 1 || <-order != i {
					t.Fatal(i, len(order))
				}
				next <- struct{}{}
			}
			synctest.Wait()
			done, err := g.Acquire(t.Context())
			check(t, err)
			done()
		})
	}
}
