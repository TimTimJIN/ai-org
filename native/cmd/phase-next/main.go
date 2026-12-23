// Command phase-next validates an explicit board. No model or shell is invoked.
package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 2 && len(os.Args) != 3 {
		os.Exit(2)
	}
	var b autopilot.Board
	d := json.NewDecoder(os.Stdin)
	d.DisallowUnknownFields()
	if d.Decode(&b) != nil || d.Decode(new(any)) != io.EOF {
		os.Exit(2)
	}
	next, e := b.Select(os.Args[1], time.Now())
	if e == nil && len(os.Args) == 3 {
		e = autopilot.SaveBoard(os.Args[2], os.Args[1], b)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if json.NewEncoder(os.Stdout).Encode(next) != nil {
		os.Exit(1)
	}
}
