package progress

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

const stamp = "2026-12-25T14:59:59Z"

var start = time.Date(2026, 12, 25, 14, 59, 59, 0, time.UTC)

const claude = `{"type":"assistant","timestamp":"` + stamp + `","sessionId":"s","message":{"id":"m","content":"PRIVATE","usage":{"input_tokens":3,"cache_read_input_tokens":2,"cache_creation_input_tokens":1,"output_tokens":4}}}`

func TestClaude(t *testing.T) {
	later := strings.ReplaceAll(strings.Replace(claude, stamp, "2026-12-25T15:00:00Z", 1), ":4", ":8")
	for _, tc := range []struct {
		line string
		skip int
	}{
		{`{"type":"user"}`, 0}, {`{"type":"assistant","message":{"model":"<synthetic>"}}`, 0}, {"", 0},
		{"{", 1}, {`{"type":"assistant"}`, 1},
		{strings.Replace(claude, ":3", ":null", 1), 1}, {strings.Replace(claude, ":3", ":-1", 1), 1}, {strings.Replace(claude, ":3", ":1.5", 1), 1},
	} {
		calls, n, err := ReadClaude(strings.NewReader(later + "\n" + claude + "\n" + tc.line))
		if err != nil || n != tc.skip || !reflect.DeepEqual(calls, []Call{{"m", "s", "claude", start, 3, 2, 1, 8}}) {
			t.Fatalf("%+v %d %v", calls, n, err)
		}
	}
	calls, n, err := ReadClaude(io.MultiReader(strings.NewReader(claude+"\n"), iotest.ErrReader(errors.New("PRIVATE"))))
	if err == nil || strings.Contains(err.Error(), "PRIVATE") || n != 0 || len(calls) != 1 {
		t.Fatal(calls, n, err)
	}
}

type spaces struct{}

func (spaces) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}
func TestLimit(t *testing.T) {
	line := func(extra int) io.Reader {
		return io.MultiReader(io.LimitReader(spaces{}, int64(maxLine-len(claude)+extra)), strings.NewReader(claude+"\r\n"))
	}
	calls, n, err := ReadClaude(io.MultiReader(line(0), line(1), strings.NewReader(strings.Replace(claude, `"m"`, `"n"`, 1))))
	if len(calls) != 2 || n != 1 || err != nil {
		t.Fatal(calls, n, err)
	}
}

func TestCodex(t *testing.T) {
	event := func(i, r, o int, w string) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":"%s","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d%s}}}}`, stamp, i, r, o, w)
	}
	meta := `{"type":"session_meta","payload":{"id":"s"}}`
	w := `,"cache_write_input_tokens":2`
	first := event(10, 4, 1, w)
	input := strings.Join([]string{first, meta, first, first, strings.Replace(meta, `"s"`, `"x"`, 1),
		`{"type":"event_msg","payload":{"type":"token_count","info":null}}`,
		event(11, 6, 2, w), event(14, 5, 3, w), event(3, 2, 4, w), event(15, 6, 5, ""), event(16, 6, 6, `,"cache_write_input_tokens":null`), "{PRIVATE"}, "\n")
	calls, n, err := ReadCodex(strings.NewReader(input))
	want := []Call{{"s#1", "s", "codex", start, 4, 4, 2, 1}, {"s#2", "s", "codex", start, 3, 1, 0, 2}, {"s#3", "s", "codex", start, 9, 6, 0, 5}}
	if n != 5 || err != nil || !reflect.DeepEqual(calls, want) {
		t.Fatal(calls, n, err)
	}
}
