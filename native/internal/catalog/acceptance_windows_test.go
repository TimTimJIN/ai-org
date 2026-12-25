package catalog

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConditions(t *testing.T) {
	for text, want := range map[string][]string{
		"": nil, " \n。\n- \n": nil, "a": {"a"},
		"a。b（c。d）。\n- e\r\n2. f。": {"a。", "b（c。d）。", "e", "f。"},
		"「a。b」と c。d）。e。":          {"「a。b」と c。", "d）。", "e。"},
		"（a。b\nc。d":               {"（a。b", "c。", "d"},
	} {
		if got := Conditions(text); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q", text, got)
		}
	}
	if b, _ := json.Marshal(AcceptanceTemplate("a。")); string(b) !=
		`{"schema_version":1,"conditions":[{"condition":"a。","result":"unverified","checked_by":"","subject":"","evidence":[],"remaining":""}]}` {
		t.Error(string(b))
	}
	if b, _ := json.Marshal(AcceptanceTemplate("")); string(b) != `{"schema_version":1,"conditions":[]}` {
		t.Error(string(b))
	}
}

func TestAcceptance(t *testing.T) {
	cases := t.TempDir()
	id := "case-" + strings.Repeat("a", 32)
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(cases, id, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	criteria := func(text string) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"schema_version": 1, "id": id, "title": "題", "objective": "", "acceptance": text, "created_at": "t"})
		put("TASK.json", string(b))
	}
	sum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	part := func(part, name, sha, shows string) string {
		return fmt.Sprintf(`{"part":%q,"file":%q,"sha256":%q,"shows":%q}`, part, name, sha, shows)
	}
	// "*" stands for the whole sentence of the entry that it is used in.
	file := func(name, sha, shows string) string {
		return part("*", name, sha, shows)
	}
	entry := func(condition, result, by, remaining string, files ...string) string {
		return fmt.Sprintf(`{"condition":%q,"result":%q,"checked_by":%q,"subject":"v1","remaining":%q,"evidence":[%s]}`, condition, result, by, remaining,
			strings.ReplaceAll(strings.Join(files, ","), `"part":"*"`, `"part":"`+strings.TrimSuffix(condition, "。")+`"`))
	}
	record := func(entries ...string) {
		put(AcceptanceFile, "\ufeff"+`{"schema_version":1,"conditions":[`+strings.Join(entries, ",")+`]}`)
	}
	look := func(verdict string, parts ...string) Acceptance {
		t.Helper()
		got, err := (Catalog{Cases: cases}).Acceptance(id)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(got)
		if got.Verdict != verdict {
			t.Errorf("want %s: %s", verdict, b)
		}
		for _, p := range parts {
			if !strings.Contains(string(b), p) {
				t.Errorf("no %q: %s", p, b)
			}
		}
		return got
	}
	put("outputs/a.txt", "A")
	put("outputs/empty.txt", "")
	put("outputs/sub/b.txt", "B")
	put("note.txt", "A")
	good := file("outputs/a.txt", sum("A"), "正常系")
	upper := file(`outputs\sub\b.txt`, strings.ToUpper(sum("B")), "例外時")

	criteria("")
	look(Unverified, "判定できません", "まだありません")
	criteria("甲。乙。")
	got := look(Unverified, "まだありません", "確認記録がない", sum("甲。乙。"))
	record(entry("甲。", "met", "x", "", good), entry("乙。", "met", "x", " ", good, upper))
	got = look(Met, `"notes":[]`, `"files":["outputs/a.txt","outputs/sub/b.txt"]`)
	if got.Case != id || got.Title != "題" || got.Conditions[0].Verdict != Met || len(got.Conditions[1].Reasons) != 0 {
		t.Error(got)
	}
	// One condition without support keeps the whole case from passing.
	record(entry("甲。", "met", "x", "", good))
	if got = look(Unverified, "確認記録がない"); got.Conditions[0].Verdict != Met || got.Conditions[1].Verdict != Unverified {
		t.Error(got)
	}
	ok := entry("甲。", "met", "x", "", good)
	for reason, second := range map[string]string{
		"まだ確認していない":      entry("乙。", "unverified", "x", "", good),
		"結果の値が不正":        entry("乙。", "Met", "x", "", good),
		"担当の記載がない":       entry("乙。", "met", " ", "", good),
		"対象の版":           strings.Replace(entry("乙。", "met", "x", "", good), `"v1"`, `" "`, 1),
		"残り：実機":          entry("乙。", "met", "x", "実機", good),
		"根拠のファイルがない":     entry("乙。", "met", "x", ""),
		"何を示すかの記載がない":    entry("乙。", "met", "x", "", file("outputs/a.txt", sum("A"), " ")),
		"変わった":           entry("乙。", "met", "x", "", file("outputs/a.txt", sum("B"), "s")),
		"ハッシュの記録がない":     entry("乙。", "met", "x", "", file("outputs/a.txt", "", "s")),
		"ファイルが空":         entry("乙。", "met", "x", "", file("outputs/empty.txt", sum(""), "s")),
		"開けない（outputs/n": entry("乙。", "met", "x", "", good, file("outputs/none", sum("A"), "s")),
		"開けない（../":       entry("乙。", "met", "x", "", file("../x", sum("A"), "s")),
		"outputs の中":     entry("乙。", "met", "x", "", file("note.txt", sum("A"), "s")),
		"この記録以外":         entry("乙。", "met", "x", "", file("outputs/Acceptance.json", sum("A"), "s")),
		"記録が複数":          entry("乙。", "met", "x", "", good) + "," + entry("乙。", "met", "x", "", good),
		"確認記録がない":        entry("乙", "met", "x", "", good),
	} {
		record(ok, second)
		if got := look(Unverified, reason); got.Conditions[1].Verdict != Unverified {
			t.Error(reason, got)
		}
	}
	// Every part of a sentence needs its own evidence.
	const long = "甲と乙、丙・丁を記録（戊）。"
	criteria(long)
	p := func(quote string) string { return part(quote, "outputs/a.txt", sum("A"), "s") }
	for _, x := range []struct {
		verdict, reason string
		quotes          []string
	}{
		{Met, "", []string{"甲と乙", "丙", "丁を記録", "戊"}},
		{Met, "", []string{"甲", "と乙", "丙", "丁を記録（戊）。"}},
		{Unverified, "根拠のない部分がある：丙丁を記録戊", []string{"甲と乙"}},
		{Unverified, "根拠のない部分がある：と", []string{"甲", "乙", "丙", "丁を記録", "戊"}},
		{Unverified, "複数の要求", []string{"甲と乙、丙・丁を記録（戊）"}},
		{Unverified, "引用がない", []string{"甲と乙", "丙", "丁を記録", "戊", "己"}},
		{Unverified, "引用がない", []string{"甲と乙", "丙", "丁を記録", "戊", " "}},
	} {
		files := []string{}
		for _, q := range x.quotes {
			files = append(files, p(q))
		}
		record(entry(long, "met", "x", "", files...))
		look(x.verdict, x.reason)
	}
	criteria("甲甲。")
	record(entry("甲甲。", "met", "x", "", p("甲")))
	look(Unverified, "1か所に決まる")
	record(entry("甲甲。", "met", "x", "", p("甲甲")))
	look(Met, `"subject":"v1"`)
	criteria("甲（乙。丙）≧1。")
	for quote, reason := range map[string]string{"甲（乙。丙）≧1。": "複数の要求", "甲": "乙丙≧1"} {
		record(entry("甲（乙。丙）≧1。", "met", "x", "", p(quote)))
		look(Unverified, reason)
	}
	record(entry("甲（乙。丙）≧1。", "met", "x", "", p("甲（乙。"), p("丙）≧1")))
	look(Met)
	for _, odd := range []string{"甲（乙。", "甲）乙（。"} {
		criteria(odd)
		record(entry(odd, "met", "x", "", p("甲"), p("乙")))
		look(Unverified, "かっこが対応せず")
	}
	const signs = "x != 1,000 km/h。"
	criteria(signs)
	for quote, reason := range map[string]string{"x": "= 1,000", "x != 1,000": "がある：km/h"} {
		record(entry(signs, "met", "x", "", p(quote)))
		look(Unverified, "根拠のない部分", reason[len(reason)-4:])
	}
	record(entry(signs, "met", "x", "", p("x"), p("= 1"), p("000 km/h")))
	look(Unverified, "がある：!,")
	record(entry(signs, "met", "x", "", p("x != 1,000 km/h。")))
	look(Met)
	// The same sentence twice cannot be told apart.
	criteria("甲。乙。甲。")
	record(ok, entry("乙。", "met", "x", "", good))
	if got = look(Unverified, "同じ文の条件が複数"); len(got.Conditions) != 3 || got.Conditions[1].Verdict != Met || got.Conditions[2].Verdict != Unverified {
		t.Error(got)
	}
	record(entry("甲。", "unmet", "x", ""))
	look(Unmet, "同じ文の条件が複数")
	criteria("甲。乙。")
	// A failure is reported even when its evidence is incomplete or contradicted.
	record(ok, entry("乙。", "unmet", "", ""))
	look(Unmet, "根拠のファイルがない")
	record(entry("乙。", "met", "x", "", good), entry("乙。", "unmet", "x", "", good))
	look(Unmet, "記録が複数")
	// All conditions must hold for one and the same version.
	record(ok, strings.Replace(entry("乙。", "met", "x", "", good), `"v1"`, `"v2"`, 1))
	if got = look(Unverified, "確認した版が違います"); got.Conditions[0].Verdict != Met || got.Conditions[1].Verdict != Met {
		t.Error(got)
	}
	// Linked files and streams are not evidence.
	if err := os.Link(filepath.Join(cases, id, "outputs", "empty.txt"), filepath.Join(cases, id, "outputs", "hard.txt")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"outputs/hard.txt", "outputs/a.txt:s", `C:\x`} {
		record(ok, entry("乙。", "met", "x", "", file(name, sum(""), "s")))
		look(Unverified, "開けない")
	}
	// Changing the criteria or the evidence takes the pass away.
	record(ok, entry("乙。", "met", "x", "", good))
	look(Met)
	criteria("甲。丙。")
	look(Unverified, "いまの完成条件にない記録です", "乙。")
	criteria("甲。")
	look(Met, "いまの完成条件にない記録です")
	record(ok, entry("乙。", "unverified", "x", "", good))
	look(Unverified, "達成していなかった条件が完成条件からなくなっています")
	record(ok)
	put("outputs/a.txt", "A2")
	look(Unverified, "変わった")

	put("outputs/a.txt", "A")
	for _, bad := range []string{"", "{", "[]", `{"schema_version":2,"conditions":[` + ok + `]}`, `{"schema_version":1,"conditions":[` + ok + `]}{}`,
		`{"schema_version":1,"conditions":[` + ok + `],"force":true}`,
		`{"schema_version":1,"conditions":[],"Conditions":[` + ok + `]}`, `{"schema_version":1,"conditions":[` + strings.Replace(ok, `"result"`, `"result":"unmet","\u0072esult"`, 1) + `]}`, "{\"schema_version\":1,\"x\":\"\xff\"}"} {
		put(AcceptanceFile, bad)
		look(Unverified, "を読めません", "確認記録がない")
	}
	if _, err := (Catalog{Cases: cases}).Acceptance("case-x"); err == nil {
		t.Error("bad id")
	}
	put("TASK.json", "{")
	if _, err := (Catalog{Cases: cases}).Acceptance(id); err == nil {
		t.Error("bad task")
	}
	if _, err := (Catalog{Cases: cases}).Criteria(id); err == nil {
		t.Error("bad task")
	}
}
