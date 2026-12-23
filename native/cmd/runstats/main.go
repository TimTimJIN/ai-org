// Command runstats reads one case ledger on stdin and prints aggregates only.
package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"flag"
	"fmt"
	"os"
)

func main() {
	from := flag.String("from-run", "", "first run after resuming")
	flag.Parse()
	if flag.NArg() != 0 {
		os.Exit(2)
	}
	m, err := autopilot.MeasureFrom(os.Stdin, *from)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(m)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
