package autopilot

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const sampleReview = `{"ID":"P1-71","Revision":3,"Author":"Codex","Priority":1,"Age":8,"Blocked":false,"Claude":"reviewed","Gemini":"unsent"}`

func TestReviewQueue(t *testing.T) {
	second := strings.Replace(sampleReview, "P1-71", "P2-1", 1)
	input := []byte("[" + second + "," + sampleReview + "]")
	got, err := ReviewQueue(input, "Gemini")
	if err != nil || !reflect.DeepEqual(got, []ReviewTarget{{"P1-71", 3}, {"P2-1", 3}}) {
		t.Fatal(got, err)
	}
	if got, err = ReviewQueue(input, "Claude"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if _, err = ReviewQueue(input, "Codex"); err == nil {
		t.Fatal("model")
	}
	for _, pair := range [][2]string{{"unsent", "sent"}, {"unsent", "reviewed"}, {"unsent", "clarify"}, {"unsent", "blocked"}, {"false", "true"}, {"Codex", "Gemini"}} {
		got, err = ReviewQueue([]byte("["+strings.Replace(sampleReview, pair[0], pair[1], 1)+"]"), "Gemini")
		if err != nil || len(got) != 0 {
			t.Fatal(pair, got, err)
		}
	}
	for _, bad := range []string{"null", "{}", "[null]", "[" + sampleReview + "," + sampleReview + "]", "[" + sampleReview + "][]"} {
		if _, err = ReviewQueue([]byte(bad), "Gemini"); err == nil {
			t.Fatal(bad)
		}
	}
	for _, pair := range [][2]string{{"false", "null"}, {`"Blocked":false,`, ""}, {"unsent", "unknown"}, {"Codex", "x"}, {"71", "01"}, {"P1", "P5"}, {"P1-71", "P1-1a"}, {"P1-71", "P1-12345"}, {"3", "0"}, {"8", "-1"}, {`"Priority":1`, `"Priority":4`}, {"false", `false,"blocked":true`}, {"false", `false,"Extra":1`}} {
		bad := strings.Replace(sampleReview, pair[0], pair[1], 1)
		if _, err = ReviewQueue([]byte("["+bad+"]"), "Gemini"); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestReviewOrder(t *testing.T) {
	row := func(id string, p, w int) string {
		return fmt.Sprintf(`{"ID":"%s","Revision":3,"Author":"Codex","Priority":%d,"Age":%d,"Blocked":false,"Claude":"reviewed","Gemini":"unsent"}`, id, p, w)
	}
	for i := 0; i < 20; i++ {
		for j := 0; j < 20; j++ {
			input := "[" + row("P1-92", i/5, i%5) + "," + row("P1-71", j/5, j%5) + "]"
			out, err := ReviewQueue([]byte(input), "Gemini")
			if err != nil || len(out) != 2 {
				t.Fatal(i, j, err)
			}
			// Independent ordinal for the 4 x 5 fixture.
			if (out[0].ID == "P1-92") != (5*(i/5)-i%5 < 5*(j/5)-j%5) {
				t.Fatal(i, j, out)
			}
		}
	}
}
