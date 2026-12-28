package autopilot

import (
	"encoding/json"
	"strings"
	"testing"
)

const timelineExample = `{"Run":"job_A","Part":0,"Lead":"Codex","Actor":"Codex","Reviewer":"Claude Code","Previous":"Claude Code","Stage":"work","Start":"2026-12-28T23:59:59+09:00","End":"2026-12-29T00:00:02+09:00","Tokens":17}`

func TestTimeline(t *testing.T) {
	b := strings.NewReplacer("job_A", "job_B", "23:59:59", "23:59:58", "00:00:02", "00:00:01").Replace(timelineExample)
	c := `{"Run":"job_A","Part":1,"Lead":"Codex","Actor":"Codex","Stage":"review_wait","Start":"2026-12-29T00:00:02+09:00","End":"2026-12-29T00:00:05+09:00","Completed":true}`
	old := `{"start":"x","end":"y","item":"z","state":"done","summary":"private"}`
	a, err := MeasureTimeline(strings.NewReader(strings.Join([]string{b, c, timelineExample, timelineExample, old}, "\n")))
	x := a.Actors["Codex"]
	if err != nil || a.Peak != 2 || a.WallMS != 4000 || a.Runs != 2 || a.Replays != 1 || a.LegacyUnattributed != 1 || x.Completed != 1 || x.StageMS["work"] != 6000 || x.StageMS["review_wait"] != 3000 || x.TokenSamples != 2 || x.Tokens != 34 || a.Handoffs["Claude Code -> Codex"] != 2 {
		t.Fatal(a, err)
	}
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "job_") {
		t.Fatal("identifier leaked")
	}
	for _, bad := range []string{
		strings.Replace(timelineExample, "17", "18", 1),
		strings.Replace(timelineExample, `"Part":0`, `"Part":null`, 1),
		strings.Replace(timelineExample, `"Part":0`, `"Part":2`, 1),
		strings.Replace(timelineExample, `"Part":0`, `"Part":0,"part":0`, 1),
		strings.Replace(timelineExample, "work", "credentials", 1),
		strings.Replace(c, "00:00:02", "00:00:01", 1),
		strings.Replace(c, "Codex", "unknown", 1),
	} {
		if _, err = MeasureTimeline(strings.NewReader(timelineExample + "\n" + bad)); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestTimelineEdges(t *testing.T) {
	for _, pair := range []struct {
		start, end string
		peak       int
		ms         int64
	}{
		{"2026-12-29T00:00:02", "2026-12-29T00:00:03", 1, 4000},
		{"2026-12-29T00:00:00", "2026-12-29T00:00:01", 2, 3000},
	} {
		b := strings.NewReplacer("job_A", "job_B", "2026-12-28T23:59:59", pair.start, "2026-12-29T00:00:02", pair.end).Replace(timelineExample)
		x, err := MeasureTimeline(strings.NewReader(timelineExample + "\n" + b))
		if err != nil || x.WallMS != pair.ms || x.Peak != pair.peak {
			t.Fatal(x, err)
		}
	}
	for _, bad := range []string{
		strings.Replace(timelineExample, "2026-12-29", "2026-12-27", 1),
		strings.Replace(timelineExample, "End", "Unfinished", 1),
		strings.Replace(timelineExample, "End", "EndTime", 1),
		strings.Replace(timelineExample, "Claude Code", "Codex", 1),
	} {
		if _, err := MeasureTimeline(strings.NewReader(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
