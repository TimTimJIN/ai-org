// Synthetic child for the isolated Windows job test. Never invoke real clients.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

func main() {
	if os.Getenv("AI_ORG_TOKEN_FILE") != "" || os.Getenv("AI_ORG_DATA") != "" {
		os.Exit(2)
	}
	for _, name := range []string{"python", "python3", "pythonw", "py", "pyw", "pypy", "pypy3"} {
		if _, e := exec.LookPath(name); !errors.Is(e, exec.ErrNotFound) {
			os.Exit(4)
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("synthetic version")
		return
	}
	if len(os.Args) != 3 || os.Args[1] != "two words" {
		os.Exit(2)
	}
	if _, err := os.Stat(".ai-org.json"); err != nil {
		os.Exit(3)
	}
	p := os.Args[2]
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		if os.WriteFile(p, []byte("failed"), 0600) != nil {
			os.Exit(5)
		}
		os.Exit(7)
	}
	if err != nil || string(data) != "failed" || os.WriteFile(p, []byte("passed"), 0600) != nil {
		os.Exit(6)
	}
}
