package main

import "testing"

func TestDisplayClassification(t *testing.T) {
	for _, x := range []struct {
		a, b   uint32
		active bool
		want   string
	}{
		{0, 0, true, "off"}, {0, 0, false, "unknown"}, {1, 1, true, "on"}, {1, 0, true, "unknown"}, {0, 2, true, "unknown"}, {2, 2, true, "on"}, {3, 3, true, "unknown"}, {1, 1, false, "unknown"},
	} {
		if got := classify(x.a, x.b, x.active); got != x.want {
			t.Fatal(x, got)
		}
	}
}

func TestOffReview(t *testing.T) {
	r := synthetic(t)
	r.Claude = true
	r.Tests = true
	zero, one := 0, 1
	off := func() string { return "off" }
	if r.reviewOK(off) {
		t.Fatal("implicit waiver")
	}
	r.OffReview = &offReview{r.Revision, &zero}
	if !r.reviewOK(off) || r.reviewOK(func() string { return "unknown" }) || r.reviewOK(func() string { return "on" }) {
		t.Fatal("state")
	}
	for i := 0; i < 6; i++ {
		v := r
		o := *r.OffReview
		v.OffReview = &o
		switch i {
		case 0:
			o.OpenMajor = nil
		case 1:
			o.OpenMajor = &one
		case 2:
			o.ClaudeRevision = ""
		case 3:
			v.Claude = false
		case 4:
			v.Tests = false
		case 5:
			v.Gemini = true
		}
		if v.reviewOK(off) {
			t.Fatal(i)
		}
	}
}
