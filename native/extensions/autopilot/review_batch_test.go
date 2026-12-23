package autopilot

import (
	"strings"
	"testing"
)

func TestReviewBatch(t *testing.T) {
	const a = `{"Item":"example","Full":{"Model":"M","Accepted":true,"Uncached":20,"CacheRead":0,"CacheWrite":0,"Output":0,"CostMicrosUSD":5},"Delta":{"Model":"M","Accepted":true,"Uncached":10,"CacheRead":0,"CacheWrite":0,"Output":0,"CostMicrosUSD":4}}`
	b := strings.Replace(a, ":20", ":80", 1)
	raw := `{"one":` + a + `,"two":` + b + `}`
	parse := func(old, new string) (ReviewBatch, error) {
		return ParseReviewBatch([]byte(strings.Replace(raw, old, new, 1)))
	}
	r, e := parse("", "")
	if e != nil || r.Pairs != 2 || r.AcceptedPairs != 2 || *r.InputSavingPercent != 80 || *r.TokenSavingPercent != 80 || *r.CostSavingPercent != 20 {
		t.Fatal(r, e)
	}
	r, e = parse(`"CacheRead":0,`, "")
	if e != nil || r.InputSavingPercent != nil || r.TokenSavingPercent != nil || r.CostSavingPercent == nil {
		t.Fatal(r, e)
	}
	r, e = parse("true", "false")
	if e != nil || r.AcceptedPairs != 1 || r.Full.Completed || !r.Delta.Completed || r.TokenSavingPercent != nil || r.CostSavingPercent != nil || r.InputSavingPercent != nil {
		t.Fatal(r, e)
	}
	for _, p := range [][2]string{{"two", "ONE"}, {"two", "!"}, {"example", "another"}, {b, strings.ReplaceAll(b, `"M"`, `"N"`)}, {":80", ":9223372036854775807"}, {":5}", ":9223372036854775807}"}, {raw, "{}"}, {raw, raw + raw}} {
		if _, err := parse(p[0], p[1]); err == nil {
			t.Fatal(p)
		}
	}
}
