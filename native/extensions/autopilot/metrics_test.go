package autopilot

import (
	"strings"
	"testing"
)

func TestMeasureRejectsAmbiguousEvents(t *testing.T) {
	const start = `{"case":"x","at":"2026-01-01T00:00:00Z","event":"start","run_id":"a"}` + "\n"
	const end = `{"case":"x","at":"2026-01-01T00:01:00Z","event":"end","run_id":"a","result":"partial","tokens":0}` + "\n"
	next := strings.NewReplacer("00:00:00", "00:02:00", "\"a\"", "\"b\"").Replace(start)
	for _, field := range []string{
		`"event":"start",`, `"RESULT":"failed",`, `"to\u006bens":55,`,
		`"at":"2026-01-01T00:04:00Z",`, `"RUN_ID":"b",`, `"case":"y",`,
		`"model":"first","Model":"second",`, `"note":"a","note":"b",`,
	} {
		bad := start + "{" + field + end[1:] + next
		for _, anchor := range []string{"", "b"} {
			if _, err := MeasureFrom(strings.NewReader(bad), anchor); err == nil || err.Error() != "invalid ledger at line 2" {
				t.Fatalf("%s anchor %q: %v", field, anchor, err)
			}
		}
	}
}

func TestMeasure(t *testing.T) {
	a := `{"case":"x","at":"2026-01-01T00:00:00Z","event":"start","run_id":"a"}
`
	b := `{"case":"x","at":"2026-01-01T00:01:00Z","event":"end","run_id":"a","result":"partial","cost_micros":5}
`
	c := strings.NewReplacer("00:00:00", "00:01:30", "\"a\"", "\"b\"").Replace(a)
	d := strings.NewReplacer("00:01:00", "00:02:00", "\"a\"", "\"b\"", "partial", "failed").Replace(b)
	window, err := MeasureFrom(strings.NewReader(a+b+c+d), "b")
	if err != nil || window.Runs != 1 || window.WorkSeconds != 30 || window.IdleSeconds != 0 || window.ElapsedSeconds != 30 || window.Failed != 1 || window.Partial != 0 || *window.CostMicros != 5 || window.ByDay["2026-01-01"]["unknown"].Runs != 1 {
		t.Fatal(window, err)
	}
	open, err := MeasureFrom(strings.NewReader(a+b+c), "b")
	if err != nil || open.Open != 1 || open.NonWorkExcessSeconds85 != nil || open.Runs != 0 || open.Utilization != nil || open.UtilizationIfGapsCappedAt30s != nil {
		t.Fatal(open, err)
	}
	for _, input := range []string{a + b, b + c + d, a + b + c + d + a} {
		if _, e := MeasureFrom(strings.NewReader(input), "b"); e == nil {
			t.Fatal("invalid anchor or history accepted")
		}
	}
	m, err := Measure(strings.NewReader(a + b + c + d))
	u := m.ByDay["2026-01-01"]["unknown"]
	if u == nil || u.Runs != 2 || u.Failed != 1 || u.WorkSeconds != 90 || u.Tokens != nil || *u.CostMicros != 10 {
		t.Fatal(u)
	}
	if err != nil || m.Runs != 2 || m.Failed != 1 || m.Partial != 1 || m.Within30s != 1 || m.IdleSeconds != 30 || *m.Utilization != 0.75 || *m.CostMicros != 10 || m.Tokens != nil {
		t.Fatal(m, err)
	}
	m, err = Measure(strings.NewReader(a + b + c))
	if err != nil || m.Open != 1 || m.ElapsedSeconds != 60 {
		t.Fatal(m, err)
	}
	for _, s := range []string{a + c, b, a + b + a, c + b, a + b + "?", a + b + strings.Replace(c, "\"x\"", "\"y\"", 1), a + strings.Replace(b, ":5", ":-1", 1)} {
		if _, err := Measure(strings.NewReader(s)); err == nil {
			t.Fatal(s)
		}
	}
}
func TestSuspended(t *testing.T) {
	a := `{"case":"x","at":"2026-01-01T00:00:00Z","event":"start","run_id":"a"}
`
	b := `{"case":"x","at":"2026-01-01T00:01:00Z","event":"end","run_id":"a","result":"partial","suspended_seconds":15}`
	m, err := MeasureFrom(strings.NewReader(a+b), "a")
	if err != nil || *m.UtilizationIfGapsCappedAt30s != 0.75 || m.NonWorkExcessSeconds85 == nil || *m.NonWorkExcessSeconds85 != 15-45.0*3/17 || m.WorkSeconds != 45 || m.SuspendedSeconds != 15 || m.IdleSeconds != 0 || m.ElapsedSeconds != 60 || *m.Utilization != 0.75 || m.ByDay["2026-01-01"]["unknown"].WorkSeconds != 45 {
		t.Fatal(m, err)
	}
	for _, input := range []string{a + strings.Replace(b, "15", "61", 1), a + strings.Replace(b, "15", "-1", 1), strings.Replace(a, "{", `{"suspended_seconds":1,`, 1) + b} {
		if _, err := MeasureFrom(strings.NewReader(input), "a"); err == nil {
			t.Fatal("invalid suspension")
		}
	}
}
func TestDailyPlanAndRework(t *testing.T) {
	a := `{"case":"x","at":"2026-01-01T23:59:30Z","event":"start","run_id":"a","estimate_minutes":1}
{"case":"x","at":"2026-01-02T00:00:30Z","event":"end","run_id":"a","result":"complete","suspended_seconds":15,"rework_seconds":5,"defect_id":"test.a"}
`
	b := `{"case":"x","at":"2026-01-02T00:00:30Z","event":"start","run_id":"b","estimate_minutes":0}
{"case":"x","at":"2026-01-02T00:01:15Z","event":"end","run_id":"b","result":"partial","defect_id":"test.a"}
`
	m, err := Measure(strings.NewReader(a + b))
	if err != nil {
		t.Fatal(err)
	}
	u := m.ByDay["2026-01-02"]["unknown"]
	if len(m.ByDay) != 1 || u.SuspendedSeconds != 15 || u.Completed != 1 || *u.CompletedPerWorkHour != 40 || *u.Plan != (Comparison{1, 60, 45, -15}) || *u.Quality != (QualitySample{2, 1, 1, 5, 45}) {
		t.Fatalf("%+v", u)
	}
	r := u.QualityRates
	if r == nil || *r.ReworkShare != 5.0/45 || *r.TimeCoverage != 0.5 || *r.RepeatShare != 0.5 {
		t.Fatal(r)
	}
	m, err = MeasureFrom(strings.NewReader(a+b), "b")
	if err != nil {
		t.Fatal(err)
	}
	u = m.ByDay["2026-01-02"]["unknown"]
	if u.Plan != nil || u.Quality.Recurrences != 0 || u.Quality.TimedRuns != 0 || u.QualityRates.ReworkShare != nil || *u.QualityRates.RepeatShare != 0 || *u.QualityRates.TimeCoverage != 0 {
		t.Fatal(u)
	}
	for _, pair := range [][2]string{{"minutes\":1", "minutes\":-1"}, {"seconds\":5", "seconds\":46"}, {"seconds\":5", "seconds\":-1"}, {"test.a", "bad id"}, {"estimate_minutes", "rework_seconds"}, {"rework_seconds", "estimate_minutes"}} {
		if _, err := Measure(strings.NewReader(strings.Replace(a, pair[0], pair[1], 1))); err == nil {
			t.Fatal(pair)
		}
	}
}
func TestDailyUnknownAndFailure(t *testing.T) {
	var u DailyUsage
	seen := map[string]bool{}
	if !u.record(event{Result: "error"}, 0, 0, seen) || u.Failed != 1 || u.CompletedPerWorkHour != nil || u.Plan != nil || u.Quality != nil {
		t.Fatal(u)
	}
	zero := 0.0
	if !u.record(event{Result: "failure", Rework: &zero}, 90, 1, seen) || u.Failed != 2 || *u.CompletedPerWorkHour != 0 || u.Plan.VarianceSeconds != 30 || u.Quality.TimedRuns != 1 || u.Quality.ReworkSeconds != 0 {
		t.Fatal(u)
	}
}

func TestDailyUsageCoverage(t *testing.T) {
	const data = `{"case":"x","event":"start","at":"2026-01-01T00:00:00Z","run_id":"a"}
{"case":"x","event":"end","at":"2026-01-01T00:00:02Z","model":"M","tokens":0,"result":"partial","run_id":"a"}
{"case":"x","event":"start","at":"2026-01-01T00:00:03Z","run_id":"b"}
{"case":"x","event":"end","at":"2026-01-01T00:00:04Z","model":"M","tokens":1,"cost_micros":0,"result":"complete","run_id":"b"}
`
	for _, from := range []string{"", "b"} {
		m, err := MeasureFrom(strings.NewReader(data), from)
		if err != nil {
			t.Fatal(err)
		}
		u := m.ByDay["2026-01-01"]["M"]
		if u.TokenRuns != u.Runs || u.CostRuns != 1 || *u.Tokens != 1 || (u.CostMicros == nil) != (from == "") {
			t.Fatal(u)
		}
	}
}

func TestQualityCoverage(t *testing.T) {
	var u DailyUsage
	seen := map[string]bool{}
	zero := 0.0
	if !u.record(event{Result: "partial", Rework: &zero}, 0, 0, seen) || *u.QualityRates != (QualityRates{}) {
		t.Fatal(u)
	}
	for _, work := range []float64{30, 60} {
		if !u.record(event{Result: "partial"}, work, 0, seen) {
			t.Fatal(u)
		}
	}
	if !u.record(event{Result: "complete", Rework: &zero}, 30, 0, seen) {
		t.Fatal(u)
	}
	r := u.QualityRates
	if *r.ReworkShare != 0 || *r.TimeCoverage != 0.25 || r.RepeatShare != nil {
		t.Fatal(r)
	}
	if !u.record(event{Result: "complete"}, 120, 0, seen) || *u.QualityRates.TimeCoverage != 0.125 {
		t.Fatal(u)
	}
}
