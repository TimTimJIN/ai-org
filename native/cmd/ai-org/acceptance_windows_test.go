package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcceptanceCommand(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AI_ORG_DATA", data)
	id := "case-" + strings.Repeat("a", 32)
	folder := filepath.Join(data, "cases", id)
	check(t, os.MkdirAll(filepath.Join(folder, "outputs"), 0700))
	write := func(name, text string) {
		t.Helper()
		check(t, os.WriteFile(filepath.Join(folder, filepath.FromSlash(name)), []byte(text), 0600))
	}
	secret := "ghp_" + strings.Repeat("Z", 20)
	write("TASK.json", `{"schema_version":1,"id":"`+id+`","title":"題","created_at":"t","objective":"","acceptance":"a<b 。`+secret+` を使う。"}`)
	show := func(args ...string) (string, error) {
		var out strings.Builder
		err := run(append([]string{"acceptance", "--case", id}, args...), &out)
		return out.String(), err
	}
	form, err := show("--template")
	check(t, err)
	if !strings.Contains(form, `"a<b 。"`) || strings.Count(form, `"unverified"`) != 2 {
		t.Error(form)
	}
	got, err := show()
	if !errors.Is(err, errNotAccepted) {
		t.Error(err)
	}
	for _, want := range []string{"判定：未確認（全2件：達成0・未達0・未確認2）", "［未確認］a&lt;b 。", "［伏せ字］", "理由：この条件の確認記録がない", "注意：確認の記録", "承認は別に必要"} {
		if !strings.Contains(got, want) {
			t.Error(want, got)
		}
	}
	if strings.Contains(got, secret) {
		t.Error("secret shown")
	}
	if got, err := show("--json"); !errors.Is(err, errNotAccepted) || !strings.Contains(got, `"verdict":"未確認"`) {
		t.Error(got, err)
	}
	// The template, filled in, is a valid record.
	write("outputs/a.txt", "A")
	form = strings.ReplaceAll(form, `"unverified"`, `"met"`)
	form = strings.ReplaceAll(form, `"subject": ""`, `"subject": "v1"`)
	form = strings.ReplaceAll(form, `"checked_by": ""`, `"checked_by": "x"`)
	for _, part := range []string{"a<b", secret + " を使う"} {
		form = strings.Replace(form, `"evidence": []`, fmt.Sprintf(`"evidence": [{"part":"%s","file":"outputs/a.txt","sha256":"%x","shows":"s"}]`, part, sha256.Sum256([]byte("A"))), 1)
	}
	write("outputs/acceptance.json", form)
	got, err = show()
	check(t, err)
	if !strings.Contains(got, "判定：達成（全2件：達成2・未達0・未確認0）") || !strings.Contains(got, "確認した版：v1\n  根拠：outputs/a.txt") {
		t.Error(got)
	}
	got, err = show("--json")
	check(t, err)
	if !strings.Contains(got, `"verdict":"達成"`) || strings.Contains(got, secret) {
		t.Error(got)
	}
	for _, args := range [][]string{{"acceptance"}, {"acceptance", "--case", id, "x"}, {"acceptance", "--case", id, "--template", "--json"}} {
		if !errors.Is(run(args, io.Discard), errArguments) {
			t.Error(args)
		}
	}
	for _, extra := range []string{"--json", "--template"} {
		if run([]string{"acceptance", "--case", "case-" + strings.Repeat("b", 32), extra}, io.Discard) == nil {
			t.Error(extra)
		}
	}
	if !errors.Is(run([]string{"acceptance", "--case", id}, brokenHelp{}), io.ErrClosedPipe) {
		t.Error("output error")
	}
}
