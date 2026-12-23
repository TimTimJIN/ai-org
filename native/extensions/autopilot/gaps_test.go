package autopilot

import (
	"strings"
	"testing"
)

func TestGapLinks(t *testing.T) {
	const lines = `{"case":"x","event":"start","run_id":"a","at":"2026-01-01T00:00:00Z"}
{"case":"x","event":"end","run_id":"a","at":"2026-01-01T00:00:20Z","result":"partial"}
{"case":"x","event":"start","run_id":"b","continued_from":"a","at":"2026-01-01T00:00:50Z"}
{"case":"x","event":"end","run_id":"b","at":"2026-01-01T00:01:10Z","result":"partial"}
{"case":"x","event":"start","run_id":"c","at":"2026-01-01T00:02:11Z"}
{"case":"x","event":"end","run_id":"c","at":"2026-01-01T00:02:31Z","result":"partial"}`
	m, err := Measure(strings.NewReader(lines))
	if err != nil {
		t.Fatal(err)
	}
	day := m.ByDay["2026-01-01"]["unknown"]
	if day.Continued != m.Continued || day.Separate != m.Separate {
		t.Fatal(day)
	}
	if err != nil || m.Continued != (GapStats{1, 1, 30, 30, 0}) || m.Separate != (GapStats{1, 0, 61, 61, 31}) || m.UtilizationIfGapsCappedAt30s == nil || *m.UtilizationIfGapsCappedAt30s != 0.5 || m.IdleSeconds != 91 || m.WorkSeconds != 60 || m.Within30s != 1 {
		t.Fatal(m, err)
	}
	m, err = MeasureFrom(strings.NewReader(lines), "b")
	if err != nil || m.Continued.Count != 0 || m.Separate.Count != 1 || m.IdleSeconds != 61 {
		t.Fatal(m, err)
	}
	for _, s := range []string{strings.Replace(lines, `"continued_from":"a"`, `"continued_from":"other"`, 1), strings.Replace(lines, `"event":"end"`, `"event":"end","continued_from":"a"`, 1)} {
		if _, err = Measure(strings.NewReader(s)); err == nil {
			t.Fatal("invalid link")
		}
	}
}
