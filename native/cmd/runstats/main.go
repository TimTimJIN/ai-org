// Command runstats reads one case ledger on stdin and prints aggregates only.
package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	m, err := autopilot.Measure(os.Stdin)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(m)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
