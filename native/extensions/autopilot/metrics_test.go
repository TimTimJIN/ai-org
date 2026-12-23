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
