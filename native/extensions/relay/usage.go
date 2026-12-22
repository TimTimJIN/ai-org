package relay

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"math"
	"unicode/utf8"
)

type Summary struct {
	Sends, Replies, InputChars, ReplyChars, InputStops int64
	CLI                                                map[string]map[string]int64
}

var invalid = errors.New("invalid relay event stream")

func add(a, b int64) (int64, error) {
	if b < 0 || a > math.MaxInt64-b {
		return 0, invalid
	}
	return a + b, nil
}

// Command reads one events.jsonl stream. No free-form log value is echoed.
func Command(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 || args[0] != "usage" {
		return errors.New("usage: ai-org relay usage < events.jsonl")
	}
	s := Summary{CLI: map[string]map[string]int64{}}
	scan := bufio.NewScanner(in)
	scan.Buffer(nil, 16<<20)
	for scan.Scan() {
		var e struct {
			Kind, Endpoint, Text string
			Usage                map[string]json.RawMessage
		}
		if !utf8.Valid(scan.Bytes()) || json.Unmarshal(scan.Bytes(), &e) != nil || e.Kind == "" {
			return invalid
		}
		var err error
		switch e.Kind {
		case "send":
			s.Sends++
			s.InputChars, err = add(s.InputChars, int64(utf8.RuneCountInString(e.Text)))
		case "reply":
			s.Replies++
			s.ReplyChars, err = add(s.ReplyChars, int64(utf8.RuneCountInString(e.Text)))
		case "input_limit":
			s.InputStops++
		case "cli_usage":
			if e.Endpoint != "codex" && e.Endpoint != "claude-code" {
				return invalid
			}
			counts := s.CLI[e.Endpoint]
			if counts == nil {
				counts = map[string]int64{}
				s.CLI[e.Endpoint] = counts
			}
			counts["events"]++
			for _, key := range []string{"input_tokens", "output_tokens", "cached_input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "reasoning_output_tokens"} {
				if v, ok := e.Usage[key]; ok {
					var n *int64
					if json.Unmarshal(v, &n) != nil || n == nil {
						return invalid
					}
					counts[key], err = add(counts[key], *n)
					if err != nil {
						return err
					}
				}
			}
		}
		if err != nil {
			return err
		}
	}
	if scan.Err() != nil {
		return invalid
	}
	return json.NewEncoder(out).Encode(s)
}
