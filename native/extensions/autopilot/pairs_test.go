package autopilot

import (
	"strings"
	"testing"
)

func TestUsagePairs(t *testing.T) {
	const a = `{"case":"x","event":"start","at":"2026-01-01T00:00:00Z","item":"task","usage_pair":"one","input_mode":"full","run_id":"a"}
{"case":"x","event":"end","at":"2026-01-01T00:00:02Z","item":"task","model":"M","tokens":100,"cost_micros":10,"result":"success","run_id":"a"}
`
	const b = `{"case":"x","event":"start","at":"2026-01-01T00:00:03Z","item":"task","usage_pair":"one","input_mode":"delta","run_id":"b"}
{"case":"x","event":"end","at":"2026-01-01T00:00:04Z","item":"task","model":"M","tokens":70,"cost_micros":12,"result":"complete","run_id":"b"}
`
	read := func(input string, from string) *UsagePair {
		t.Helper()
		m, err := MeasureFrom(strings.NewReader(input), from)
		if err != nil {
			t.Fatal(err)
		}
		return m.ByItem["task"].ByModel["M"].Pairs["one"]
	}
	p := read(a+b, "")
	if *p.TokenSavingPercent != 30 || *p.CostSavingPercent != -20 {
		t.Fatal(p)
	}
	for _, s := range []string{a, a + strings.Replace(b, "complete", "partial", 1), a + strings.Replace(b, "complete", "failed", 1), a + strings.Replace(b, `"M"`, `"N"`, 1), a + strings.Replace(b, "one", "two", 1)} {
		p = read(s, "")
		if p.TokenSavingPercent != nil || p.CostSavingPercent != nil {
			t.Fatal(p)
		}
	}
	if read(a+b, "b").TokenSavingPercent != nil {
		t.Fatal("cross-window comparison")
	}
	p = read(strings.Replace(a, "100", "0", 1)+strings.Replace(b, `"cost_micros":12,`, "", 1), "")
	if p.TokenSavingPercent != nil || p.CostSavingPercent != nil {
		t.Fatal(p)
	}
	for _, s := range []string{strings.Replace(b, "delta", "full", 1), strings.Replace(b, "delta", "invalid", 1), strings.Replace(b, `"M"`, `""`, 1), strings.Replace(b, "task", "wrong", 1), strings.Replace(b, `"usage_pair":"one",`, "", 1), strings.Replace(b, `"result"`, `"input_mode":"delta","result"`, 1)} {
		if _, err := Measure(strings.NewReader(a + s)); err == nil {
			t.Fatal(s)
		}
	}
}
