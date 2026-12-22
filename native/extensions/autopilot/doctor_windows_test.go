package autopilot

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctor(t *testing.T) {
	t.Setenv("AI_ORG_TOKEN_FILE", "private-path")
	t.Setenv("ANTHROPIC_API_KEY", "private-key")
	t.Setenv("OPENAI_API_KEY", "private-key")
	if strings.Contains(strings.Join(environment(), ";"), "private-") {
		t.Fatal("env")
	}
	for _, live := range []bool{false, true} {
		var dirs, values []string
		calls := 0
		invoke := func(_ context.Context, side, dir string, args []string, prompt string) ([]byte, error) {
			calls++
			dirs = append(dirs, dir)
			if args[0] == "--version" {
				return []byte("test"), nil
			}
			if !live {
				t.Fatal("unexpected model call")
			}
			value, err := os.ReadFile(filepath.Join(dir, "probe.txt"))
			if err != nil || len(value) != 32 || strings.Contains(prompt, string(value)) {
				t.Fatal("bad challenge")
			}
			values = append(values, string(value))
			flags := strings.Join(args, " ")
			if side == "claude" {
				if !strings.Contains(flags, "--tools Read") || !strings.Contains(flags, "--strict-mcp-config") {
					t.Fatal(flags)
				}
				return []byte(`{"result":"` + string(value) + `"}`), nil
			}
			if !strings.Contains(flags, "--sandbox read-only") || !strings.Contains(flags, "--ignore-user-config") {
				t.Fatal(flags)
			}
			return []byte(`{"type":"item.completed","item":{"type":"agent_message","text":"` + string(value) + `"}}
{"type":"turn.completed"}`), nil
		}
		report, e := diagnose(context.Background(), live, invoke)
		if e != nil || len(report) != 2 || calls != map[bool]int{false: 2, true: 4}[live] {
			t.Fatal(e, calls)
		}
		data, _ := json.Marshal(report)
		for _, d := range report {
			if !d.Installed || live && (d.Read == nil || !*d.Read) || !live && d.Read != nil {
				t.Fatal(d)
			}
		}
		for _, value := range values {
			if strings.Contains(string(data), value) {
				t.Fatal("leaked")
			}
		}
		for _, dir := range dirs {
			if _, e := os.Stat(dir); !os.IsNotExist(e) {
				t.Fatal("remains")
			}
		}
	}
}
