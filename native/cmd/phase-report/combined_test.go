package main

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestCombined(t *testing.T) {
	var out, raw, page bytes.Buffer
	r := report{AsOf: time.Now(), Revision: 17, Monitor: "paused", Evidence: map[string]audit{"P1-74": {Stage: "blocked"}}}
	if combined(&out, r) != nil || json.NewEncoder(&raw).Encode(r) != nil || dashboard(&page, r) != nil {
		t.Fatal("encode")
	}
	var both artifacts
	if json.Unmarshal(out.Bytes(), &both) != nil || both.ReportJSON != raw.String() || both.HTML != page.String() {
		t.Fatal("artifact mismatch")
	}
	out.Reset()
	r.Runs.WorkSeconds = math.NaN()
	if combined(&out, r) == nil || out.Len() != 0 {
		t.Fatal("partial output")
	}
	if run([]string{"-both", "dir", "owner", "1", "watch", "start", "baseline"}) == nil {
		t.Fatal("combined delta accepted")
	}
}
