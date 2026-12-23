package autopilot

import (
	"strings"
	"testing"
)

func TestReviewPair(t *testing.T) {
	const raw = `{"Item":"sample","Full":{"Model":"M","Accepted":true,"Uncached":10,"CacheRead":40,"CacheWrite":50,"Output":20,"CostMicrosUSD":10},"Delta":{"Model":"M","Accepted":true,"Uncached":10,"CacheRead":0,"CacheWrite":60,"Output":20,"CostMicrosUSD":12}}`
	parse := func(a, b string) (ReviewComparison, error) {
		return ParseReviewPair([]byte(strings.Replace(raw, a, b, 1)))
	}
	r, e := parse("x", "x")
	if e != nil || *r.InputSavingPercent != 30 || *r.TokenSavingPercent != 25 || *r.CostSavingPercent != -20 {
		t.Fatal(r, e)
	}
	r, e = parse(`"CacheRead":0,`, "")
	if e != nil || r.InputSavingPercent != nil || r.TokenSavingPercent != nil || r.CostSavingPercent == nil {
		t.Fatal(r, e)
	}
	r, e = parse("true", "false")
	if e != nil || r.InputSavingPercent != nil || r.TokenSavingPercent != nil || r.CostSavingPercent != nil {
		t.Fatal(r, e)
	}
	for _, p := range [][2]string{{"40", "-1"}, {"50", "9223372036854775807"}, {`"M"`, `"N"`}, {`"Output":20`, `"Output":20,"output":21`}, {`"Full":`, `"Full":{},"Full":`}, {`"Output"`, `"Body"`}, {"12}", "-1}"}} {
		if _, err := parse(p[0], p[1]); err == nil {
			t.Fatal(p)
		}
	}
}
