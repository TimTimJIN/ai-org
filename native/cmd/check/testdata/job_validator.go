// Synthetic child for the isolated Windows job test. Never invoke real clients.
package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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
	if name := filepath.Base(os.Args[0]); name == "codex.exe" || name == "claude.exe" {
		reply(name)
		return
	}
	if len(os.Args) != 3 || (os.Args[1] != "two words" && os.Args[1] != "--fixture-child") {
		os.Exit(2)
	}
	if _, err := os.Stat(".ai-org.json"); err != nil {
		os.Exit(3)
	}
	// Exercise one more generation under the same Windows job. Both
	// processes must pass the environment and working directory checks.
	if os.Args[1] == "two words" {
		self, err := os.Executable()
		if err != nil {
			os.Exit(17)
		}
		cmd := exec.Command(self, "--fixture-child", os.Args[2])
		if err := cmd.Run(); err != nil {
			if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 7 {
				os.Exit(7)
			}
			os.Exit(18)
		}
		return
	}
	p := os.Args[2]
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		if os.WriteFile(p, []byte("child failed"), 0600) != nil {
			os.Exit(5)
		}
		os.Exit(7)
	}
	if err != nil || string(data) != "child failed" || os.WriteFile(p, []byte("child passed"), 0600) != nil {
		os.Exit(6)
	}
}

// No network, model or shell. Accept the disposable challenge only.
func reply(name string) {
	dir, err := os.Getwd()
	if err != nil || filepath.Dir(dir) != os.Getenv("LOCALAPPDATA") || !strings.HasPrefix(filepath.Base(dir), "ai-org-probe-") {
		os.Exit(8)
	}
	value, err := os.ReadFile("probe.txt")
	if err != nil || len(value) != 32 {
		os.Exit(9)
	}
	if _, err = hex.DecodeString(string(value)); err != nil {
		os.Exit(9)
	}
	args := os.Args[1:]
	if len(args) < 2 || !strings.Contains(args[len(args)-1], "probe.txt") || strings.Contains(args[len(args)-1], string(value)) {
		os.Exit(10)
	}
	flags := args[:len(args)-1]
	root := os.Getenv("LOCALAPPDATA")
	mode, err := os.ReadFile(filepath.Join(root, "reply-mode"))
	if err != nil || !slices.Contains([]string{"none", "claude.exe", "codex.exe", "both", "exit-claude.exe", "exit-codex.exe", "exit"}, string(mode)) {
		os.Exit(11)
	}
	faulty := string(mode) == name || string(mode) == "both"
	if name == "claude.exe" {
		if !slices.Equal(flags, []string{"-p", "--output-format", "json", "--no-session-persistence", "--setting-sources", "project", "--permission-mode", "dontAsk", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--tools", "Read", "--allowedTools", "Read", "--"}) {
			os.Exit(12)
		}
		fmt.Printf(`{"is_error":%t,"result":"%s"}`, faulty, value)
	} else {
		if !slices.Equal(flags, []string{"exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules", "--sandbox", "read-only", "-c", `approval_policy="never"`, "-c", "sandbox_workspace_write.network_access=false", "--json"}) {
			os.Exit(13)
		}
		fmt.Printf(`{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}`, value)
		fmt.Println()
		if !faulty {
			fmt.Println(`{"type":"turn.completed"}`)
		}
	}
	// A negative report alone cannot distinguish a rejected reply from a
	// fixture which exited before producing the requested response.
	f, err := os.OpenFile(filepath.Join(root, "receipt-"+string(mode)+"-"+name+".txt"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(14)
	}
	_, err = f.WriteString("sent")
	if f.Close() != nil || err != nil {
		os.Exit(15)
	}
	// Valid-looking output must not override an unsuccessful process exit.
	if string(mode) == "exit" || string(mode) == "exit-"+name {
		os.Exit(16)
	}
}
