package autopilot

import (
	"strings"
	"testing"
)

func TestMeasuredChecks(t *testing.T) {
	const a = `{"case":"x","at":"2026-01-01T00:00:00Z","event":"start","run_id":"a"}
{"case":"x","at":"2026-01-01T00:01:00Z","event":"end","run_id":"a","result":"partial"}
`
	const b = `{"case":"x","at":"2026-01-01T00:02:00Z","event":"start","run_id":"b"}
{"case":"x","at":"2026-01-01T00:03:00Z","event":"end","run_id":"b","result":"partial","test_seconds":12.25,"review_count":2,"defect_id":"d"}
`
	const c = `{"case":"x","at":"2026-01-01T00:04:00Z","event":"start","run_id":"c"}
{"case":"x","at":"2026-01-01T00:05:00Z","event":"end","run_id":"c","result":"partial","test_seconds":0,"review_count":0,"defect_id":"d"}
`
	usage := func(s string) *DailyUsage {
		m, err := Measure(strings.NewReader(s))
		if err != nil {
			t.Fatal(err)
		}
		return m.ByDay["2026-01-01"]["unknown"]
	}
	if u := usage(a); u.ObservedReviews != nil || u.ObservedTestSeconds != nil {
		t.Fatal(u)
	}
	if u := usage(a + b + c); u.Runs != 3 || u.TestRuns != 2 || u.ReviewRuns != 2 || *u.ObservedTestSeconds != 12.25 || *u.ObservedReviews != 2 || u.WorkSeconds != 180 || u.Quality.Recurrences != 1 {
		t.Fatal(u)
	}
	for _, s := range []string{
		strings.Replace(a, "{", `{"review_count":0,`, 1),
		strings.Replace(b, "12.25", "-1", 1),
		strings.Replace(b, "12.25", `12.25,"suspended_seconds":48`, 1),
		strings.Replace(b, `count":2`, `count":-1`, 1),
		b + strings.Replace(c, `count":0`, `count":9223372036854775807`, 1),
	} {
		if _, err := Measure(strings.NewReader(s)); err == nil {
			t.Fatal(s)
		}
	}
}
