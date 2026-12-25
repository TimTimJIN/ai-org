package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestRedaction(t *testing.T) {
	m := measure(100, func(i, attempt int) error {
		if attempt == 0 {
			return fmt.Errorf("SECRET/fake: %w", os.ErrNotExist)
		}
		return fmt.Errorf("SECRET synthetic")
	})
	b, e := json.Marshal(m)
	if e != nil || strings.Contains(string(b), "SECRET") || m.Retries != 100 || m.Failures != 100 || m.P99ns < m.P95ns {
		t.Fatal("invalid report")
	}
}
func TestQueueSample(t *testing.T) {
	m, e := benchmark()
	if e != nil || !m.validQueueSample() {
		t.Fatal(m, e)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Queue metrics: %s", raw)
}

func TestQueueMetricsContract(t *testing.T) {
	for _, c := range []struct {
		n        int
		p95, p99 int64
	}{{0, 0, 0}, {1, 1, 1}, {19, 19, 19}, {20, 19, 20}, {99, 95, 99}, {100, 95, 99}, {101, 96, 100}, {1000, 950, 990}} {
		times := make([]int64, c.n)
		for i := range times {
			times[i] = int64(c.n - i)
		}
		if a, b := percentiles(times); a != c.p95 || b != c.p99 {
			t.Fatalf("n=%d got %d %d", c.n, a, b)
		}
	}
	good := metrics{Samples: 1000, Retries: 50, Failures: 10, P95ns: 4, P99ns: 4, AllocationBytes: 1, HeapAfter: 1}
	if !good.validQueueSample() {
		t.Fatal("valid tie rejected")
	}
	for i, change := range []func(*metrics){
		func(m *metrics) { m.Samples-- }, func(m *metrics) { m.Retries++ }, func(m *metrics) { m.Failures-- },
		func(m *metrics) { m.P95ns = 0 }, func(m *metrics) { m.P99ns-- },
		func(m *metrics) { m.AllocationBytes = 0 }, func(m *metrics) { m.HeapAfter = 0 },
	} {
		m := good
		change(&m)
		if m.validQueueSample() {
			t.Fatalf("invalid metric %d accepted", i)
		}
	}
}
