package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntakeCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		check(t, os.WriteFile(p, []byte(text), 0600))
		return p
	}
	secret := "ghp_" + strings.Repeat("Z", 20)
	request := write("request.txt", "\ufeff青いページを作る。金曜まで。鍵は "+secret+"。")
	show := func(record string) (string, error) {
		var out strings.Builder
		err := run([]string{"intake", "--request", request, "--record", write("record.json", record)}, &out)
		return out.String(), err
	}
	got, err := show(`{"schema_version":1,"explicit":[{"text":"色は青","quote":"青いページを作る"},{"text":"期限","quote":"木曜"}],
		"assumed":[{"text":"公開もする","basis":"ページとある","impact":"high"},{"text":"色の濃さ","basis":"例","impact":"low"}],
		"open":[{"question":"文字の大きさ","impact":"low","default":"16px","reversible":true},{"question":"公開先","impact":"medium","default":"","reversible":true}]}`)
	if !errors.Is(err, errNotReady) {
		t.Error(err)
	}
	for _, want := range []string{"確認が必要", "■ 利用者に確かめること（2件）\n・［影響大］公開もする（推測。根拠：ページとある）\n・［影響中］公開先\n利用者の回答は", "■ 整理の誤り（1件）", "出てこない文（2件）\n・金曜まで\n", "［伏せ字］",
		"■ 確かめずに進めること（2件）\n・［影響小］色の濃さ（推測。根拠：例）\n・［影響小］文字の大きさ（既定の案：16px）"} {
		if !strings.Contains(got, want) {
			t.Error(want, got)
		}
	}
	if strings.Contains(got, secret) {
		t.Error("secret shown")
	}
	const all = `{"schema_version":1,"explicit":[{"text":"a","quote":"青いページを作る。金曜まで。"},{"text":"b","quote":"鍵は %"}],"assumed":[],"open":[]}`
	if got, err = show(strings.Replace(all, "%", secret, 1)); err != nil || !strings.Contains(got, "確認待ちなし") || strings.Contains(got, "■") {
		t.Error(got, err)
	}
	// An answer of the owner becomes part of the request and settles the question.
	old := request
	request = write("short.txt", "青いページを作る。")
	answers := write("answers.txt", "\ufeff公開先は？ → 社内だけ")
	settled := write("settled.json", `{"schema_version":1,"explicit":[{"text":"色は青","quote":"青いページを作る"},{"text":"公開先は社内","quote":"公開先は？ → 社内だけ"}],"assumed":[],"open":[]}`)
	if err = run([]string{"intake", "--request", request, "--record", settled}, io.Discard); !errors.Is(err, errNotReady) {
		t.Error(err)
	}
	check(t, run([]string{"intake", "--request", request, "--record", settled, "--answers", answers}, io.Discard))
	if err = run([]string{"intake", "--request", request, "--record", settled, "--answers", write("none.txt", "")}, io.Discard); err == nil || errors.Is(err, errNotReady) {
		t.Error(err)
	}
	request = old
	if _, err = show("{"); err == nil {
		t.Error("bad record")
	}
	good := write("good.json", strings.Replace(all, "%", secret, 1))
	for _, args := range [][]string{{}, {"--request", request}, {"--record", good}, {"--request", request, "--record", good, "x"}} {
		if err := run(append([]string{"intake"}, args...), io.Discard); !errors.Is(err, errArguments) {
			t.Error(args, err)
		}
	}
	for _, bad := range []string{filepath.Join(dir, "none"), write("empty", " \n"), write("bytes", "\xff"), write("large", strings.Repeat("a", 256<<10+1))} {
		for _, args := range [][]string{{"--request", bad, "--record", good}, {"--request", request, "--record", bad}} {
			if err := run(append([]string{"intake"}, args...), io.Discard); err == nil || errors.Is(err, errNotReady) {
				t.Error(args, err)
			}
		}
	}
	if err := run([]string{"intake", "--request", request, "--record", good}, brokenHelp{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Error(err)
	}
}
