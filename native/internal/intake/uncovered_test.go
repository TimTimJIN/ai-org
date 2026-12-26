package intake

import (
	"reflect"
	"testing"
)

func TestQuoteInTwoPlaces(t *testing.T) {
	for quote, bad := range map[string]int{"公開": 1, "ああ": 1, "。公開": 0, "公開しない": 0} {
		if r := Check("公開しない。公開。あああ", Record{Explicit: []Explicit{{"a", quote}}}); len(r.Problems) != bad {
			t.Error(quote, r.Problems)
		}
	}
}

func TestUncovered(t *testing.T) {
	for _, x := range []struct {
		request string
		quotes  []string
		want    []string
	}{
		{"", nil, nil}, {" 。\n", nil, nil}, {"a。b", nil, []string{"a", "b"}},
		{"公開しない。公開", []string{"公開しない"}, []string{"公開"}},
		{"公開しない。公開", []string{"公開しない", "。公開"}, nil},
		{"青で作る、金曜まで。", []string{"青で作る", "金曜まで"}, []string{"青で作る、金曜まで"}},
		{"青で作る、金曜まで。", []string{"青で作る、", "金曜まで"}, nil},
		{"a b\r\nc", []string{"a", "b"}, []string{"c"}},
	} {
		if got := Uncovered(x.request, x.quotes); !reflect.DeepEqual(got, x.want) {
			t.Errorf("%q %q: %q", x.request, x.quotes, got)
		}
	}
}
