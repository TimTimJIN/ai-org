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
	flag.Parse()
	if flag.NArg() != 0 {
		os.Exit(2)
	}
	var m any
	var err error
	if *pair || *batch {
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
