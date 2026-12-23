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
	if e != nil || m.Samples != 1000 || m.Failures != 10 || m.Retries != 50 || m.P99ns < m.P95ns {
		t.Fatal(m, e)
	}
}
