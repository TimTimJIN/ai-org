package main

import (
	"fmt"
	"os"
	"time"

	"ai-org/turn"
)

func main() {
	out, code := run(os.Args[1:], time.Now())
	fmt.Print(out)
	os.Exit(code)
}

func run(args []string, now time.Time) (string, int) {
	if len(args) >= 3 && args[0] == "--config" {
		if cfg, err := turn.LoadConfig(args[1]); err == nil {
			return turn.Run(cfg, now, args[2:])
		}
	}
	return "ERROR 設定または引数が不正です\n", 1
}
