package main

import (
	"ai-org/native/extensions/autopilot"
	"strings"
	"testing"
)

func TestCalibration(t *testing.T) {
	const ledger = `{"case":"x","at":"2026-01-01T00:00:00Z","event":"start","run_id":"a","item":"one","estimate_minutes":2}
{"case":"x","at":"2026-01-01T00:03:30Z","event":"end","run_id":"a","item":"one","result":"success","suspended_seconds":30,"model":"example","tokens":12,"cost_micros":9}
{"case":"x","at":"2026-01-01T00:03:30Z","event":"start","run_id":"b","item":"one","estimate_minutes":1}
{"case":"x","at":"2026-01-01T00:04:30Z","event":"end","run_id":"b","item":"one","result":"partial"}
{"case":"x","at":"2026-01-01T00:04:30Z","event":"start","run_id":"c","item":"one","estimate_minutes":1}
{"case":"x","at":"2026-01-01T00:05:00Z","event":"end","run_id":"c","item":"one,two","result":"complete"}`
	m, err := autopilot.Measure(strings.NewReader(ledger))
	if err != nil {
		t.Fatal(err)
	}
	u := m.ByItem["one"]
	if *u.ByModel["example"].Tokens != 12 || *u.ByModel["example"].CostMicros != 9 || u.ByModel["unknown"].Tokens != nil || u.ByModel["unknown"].WorkSeconds != 60 {
		t.Fatal(u)
	}
	if u.WorkSeconds != 240 || u.Runs != 2 || m.UnattributedSeconds != 30 || m.WorkSeconds != 270 {
		t.Fatal(m)
	}
	n := 4
	h := handoff{Steps: []step{{ID: "one", EstimateMinutes: &n}, {ID: "two", EstimateMinutes: &n}}}
	h.calibrate(m)
	if *h.Steps[0].AdjustedMinutes != 6 || h.Steps[0].CalibrationRuns != 1 || n != 4 || h.Steps[1].AdjustedMinutes != nil || u.AdjustedMinutes(nil) != nil {
		t.Fatal(h)
	}
	m, err = autopilot.MeasureFrom(strings.NewReader(ledger), "b")
	if err != nil {
		t.Fatal(err)
	}
	h.calibrate(m)
	if h.Steps[0].AdjustedMinutes != nil || h.Steps[0].CalibrationRuns != 0 || m.ByItem["one"].WorkSeconds != 60 {
		t.Fatal(h, m)
	}
}
