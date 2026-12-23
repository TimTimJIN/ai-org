package autopilot

import (
	"strings"
	"testing"
)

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
	if err != nil || open.Open != 1 || open.Runs != 0 || open.Utilization != nil {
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
	if err != nil || m.WorkSeconds != 45 || m.SuspendedSeconds != 15 || m.IdleSeconds != 0 || m.ElapsedSeconds != 60 || *m.Utilization != 0.75 || m.ByDay["2026-01-01"]["unknown"].WorkSeconds != 45 {
		t.Fatal(m, err)
	}
	for _, input := range []string{a + strings.Replace(b, "15", "61", 1), a + strings.Replace(b, "15", "-1", 1), strings.Replace(a, "{", `{"suspended_seconds":1,`, 1) + b} {
		if _, err := MeasureFrom(strings.NewReader(input), "a"); err == nil {
			t.Fatal("invalid suspension")
		}
	}
}
