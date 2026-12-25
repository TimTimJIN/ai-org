// Command measure runs a repeatable, local queue-planning benchmark.
// Output has no free-form fields for paths, prompts or error messages.
package main

import (
	"ai-org/native/extensions/autopilot"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"time"
)

type metrics struct {
	Samples, Retries, Failures int
	P95ns, P99ns               int64
	AllocationBytes, HeapAfter uint64
}

func measure(n int, attempt func(int, int) error) metrics {
	times := make([]int64, n)
	var start, end runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&start)
	m := metrics{Samples: n}
	for i := range times {
		at := time.Now()
		err := attempt(i, 0)
		if errors.Is(err, os.ErrNotExist) {
			m.Retries++
			err = attempt(i, 1)
		}
		if err != nil {
			m.Failures++
		}
		times[i] = time.Since(at).Nanoseconds()
	}
	runtime.ReadMemStats(&end)
	m.P95ns, m.P99ns = percentiles(times)
	m.AllocationBytes = end.TotalAlloc - start.TotalAlloc
	m.HeapAfter = end.HeapAlloc
	return m
}

// percentiles consumes the sample buffer. Use nearest ranks, including for
// sample counts that are not multiples of 100.
func percentiles(times []int64) (int64, int64) {
	n := len(times)
	if n == 0 {
		return 0, 0
	}
	slices.Sort(times)
	return times[(95*n+99)/100-1], times[(99*n+99)/100-1]
}

func (m metrics) validQueueSample() bool {
	return m.Samples == 1000 && m.Retries == 50 && m.Failures == 10 && m.P95ns > 0 && m.P99ns >= m.P95ns && m.AllocationBytes > 0 && m.HeapAfter > 0
}

func benchmark() (metrics, error) {
	dir, e := os.MkdirTemp("", "queue-bench-")
	if e != nil {
		return metrics{}, e
	}
	defer os.RemoveAll(dir)
	root, e := os.OpenRoot(dir)
	if e != nil {
		return metrics{}, e
	}
	defer root.Close()
	const id = "case-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	name := "queue-" + id
	q := []byte(`{"case":"` + id + `","project":"test","steps":[{"id":"a","task":"fixture"}]}`)
	if e = root.WriteFile(name+".json", q, 0600); e != nil {
		return metrics{}, e
	}
	state := fmt.Sprintf(`{"digest":"%x","next":0,"pending":""}`, sha256.Sum256(q))
	if e = root.WriteFile(name+".state.json", []byte(state), 0600); e != nil {
		return metrics{}, e
	}
	at := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	invalid := errors.New("unexpected decision")
	unexpected := false
	attempt := func(i, retry int) error {
		if retry == 0 && i%20 == 0 {
			return os.ErrNotExist
		}
		p, e := autopilot.Inspect(root, id, at)
		if e != nil || p.State != "ready" {
			unexpected = true
			return invalid
		}
		if i%100 == 0 {
			return os.ErrPermission
		}
		return nil
	}
	m := measure(1000, attempt)
	if unexpected {
		return metrics{}, invalid
	}
	return m, nil
}
func main() {
	m, e := benchmark()
	if e != nil || !m.validQueueSample() {
		fmt.Fprintln(os.Stderr, "benchmark failed")
		os.Exit(1)
	}
	if json.NewEncoder(os.Stdout).Encode(m) != nil {
		os.Exit(1)
	}
}
