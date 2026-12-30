package releasejournal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJournal(t *testing.T) {
	base := t.TempDir()
	if Blocked(base) {
		t.Fatal("no prior release")
	}
	line := func(result string) string {
		b, err := json.Marshal(Entry{At: time.Now(), From: "v1.0.0", To: "v1.0.1-rc.1", Revision: strings.Repeat("a", 40), Result: result})
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	begin := line("begin")
	manual := begin + line("manual-intervention")
	other := line("prepared") + line("preparation-failed") + line("activation-failed") + line("routine-deferred") + line("routine-preparation-failed") + line("routine-tests-failed")
	check := func(want bool, texts ...string) {
		for _, text := range texts {
			if err := os.WriteFile(filepath.Join(base, "release-history.jsonl"), []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			if Blocked(base) != want {
				t.Errorf("blocked=%t wanted for %q", want, text)
			}
		}
	}
	check(false, other, begin+line("activated")+other, begin+line("restored")+other, manual+other+line("recovered"))
	check(true, "", "{}\n", "bad\n"+other, begin, manual, manual+other, begin+other, begin+begin, begin+line("unknown"), manual+line("activated"), begin+strings.Replace(line("restored"), "v1.0.0", "v1.1.0", 1), strings.TrimSpace(other), strings.Replace(other, "{", "{\"Result\":\"begin\",", 1))
}
