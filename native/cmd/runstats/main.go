// Command runstats reads one case ledger on stdin and prints aggregates only.
package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	from := flag.String("from-run", "", "first run after resuming")
	pair := flag.Bool("review-pair", false, "compare two sanitized reviews without adding work time")
	batch := flag.Bool("review-batch", false, "aggregate named review pairs for one item and model")
	timeline := flag.Bool("timeline", false, "measure sanitized JSONL intervals separately from legacy rows")
	var queue string
	flag.Func("review-queue", "list unsent independent review candidates for Claude or Gemini", func(value string) error {
		if queue != "" || (value != "Claude" && value != "Gemini") {
			return fmt.Errorf("specify exactly one reviewer")
		}
		queue = value
		return nil
	})
	flag.Parse()
	if flag.NArg() != 0 || queue != "" && flag.NFlag() != 1 {
		os.Exit(2)
	}
	var m any
	var err error
	if *timeline {
		if flag.NFlag() != 1 {
			os.Exit(2)
		}
		m, err = autopilot.MeasureTimeline(os.Stdin)
	} else if queue != "" {
		raw, e := io.ReadAll(io.LimitReader(os.Stdin, (1<<20)+1))
		if e != nil || len(raw) > 1<<20 {
			os.Exit(1)
		}
		m, err = autopilot.ReviewQueue(raw, queue)
	} else if *pair || *batch {
		if *from != "" || *pair && *batch {
			os.Exit(2)
		}
		raw, e := io.ReadAll(os.Stdin)
		if e != nil {
			os.Exit(1)
		}
		if *batch {
			m, err = autopilot.ParseReviewBatch(raw)
		} else {
			m, err = autopilot.ParseReviewPair(raw)
		}
	} else {
		m, err = autopilot.MeasureFrom(os.Stdin, *from)
	}
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(m)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
