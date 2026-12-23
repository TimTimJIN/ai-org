package autopilot

import "testing"

func TestAmbiguousPlanInputs(t *testing.T) {
	for _, s := range []string{
		`{"max_runs_per_day":0,"max_runs_per_day":3}`,
		`{"Windows":[{"start":"23:10"}]}`,
		`{"windows":[{"start":"22:00","end":"23:00","mode":"watch","mode":"unattended"}]}`,
		`{"windows":[{"start":"22:00","end":"23:00","Mode":"unattended"}]}`,
	} {
		if _, e := parseLimits([]byte(s)); e == nil {
			t.Error("accepted limits", s)
		}
	}
	for _, s := range []string{
		`{"entries":[],"entries":[]}`,
		`{"Entries":[]}`,
		`{"entries":[{"case":"` + a + `","project":"a","enabled":false,"enabled":true}]}`,
		`{"entries":[{"case":"` + a + `","project":"a","Enabled":true}]}`,
	} {
		if _, e := schedule([]byte(s)); e == nil {
			t.Error("accepted schedule", s)
		}
	}
	start := `{"case":"` + a + `","day":"2026-01-01","event":"start","run_id":"x"}`
	end := `{"case":"` + a + `","day":"2026-01-01","event":"end","run_id":"x","minutes":60,"minutes":0}`
	if _, _, _, e := usage([]byte(start+"\n"+end), "2026-01-01", limits{Run: 60}); e == nil {
		t.Error("ambiguous billed minutes")
	}
}
