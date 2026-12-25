//go:build windows

package editing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// These run without the recorded corpus and pin the decisions one by one.

func TestRuleText(t *testing.T) {
	for _, r := range "\t\n\v\f\r\x1c\x1d\x1e\x1f \u0085\u00a0\u1680\u2000\u2005\u200a\u2028\u2029\u202f\u205f\u3000" {
		if !isSpace(r) {
			t.Errorf("%U is a space in Python", r)
		}
	}
	for _, r := range "\x00\x08\x0e\x1b!\u0084\u0086\u009f\u00a1\u167f\u1681\u1fff\u200b\u2027\u202a\u202e\u2030\u205e\u2060\u2fff\u3001\ufeffa" {
		if isSpace(r) {
			t.Errorf("%U is no space in Python", r)
		}
	}
	for e, want := range map[*failure]string{{"unicode", ""}: "unicode", {"value", "理由"}: "理由"} {
		if e.Error() != want {
			t.Error(e.Error(), want)
		}
	}
	for s, want := range map[string]bool{"": true, "\x00\x7f": true, "a\u0080": false, "あ": false} {
		if isASCII(s) != want {
			t.Errorf("%q", s)
		}
	}
	for raw, want := range map[string]string{"\xff": "unicode", "": "json", "{": "json", "{} {}": "json", "{}]": "json", "\ufeff{}": "json", " {} \n": ""} {
		_, f := decodeRecord([]byte(raw))
		if got := ""; f != nil && f.kind != want || f == nil && got != want {
			t.Errorf("%q: %v", raw, f)
		}
	}
	for in, want := range map[string]string{
		"a\u2028b\u2029": "\"a\u2028b\u2029\"", `\u2028`: `"\\u2028"`, `\`: `"\\"`, "<&>": `"<&>"`, "\n\"": `"\n\""`, "\u2028": "\"\u2028\"", "\x01": `"\u0001"`,
	} {
		got, f := savedJSON(object{"k": in})
		if f != nil || string(got) != "{\n  \"k\": "+want+"\n}" {
			t.Errorf("%q: %s %v", in, got, f)
		}
	}
	if _, f := savedJSON(object{"k": func() {}}); f == nil {
		t.Error("saved what JSON cannot hold")
	}
}

const (
	reqA   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	active = `{"state":"active","direction":"d","request_id":"` + reqA + `","requested_at":"t"}`
	paused = `{"state":"paused","direction":"d","request_id":"` + reqA + `","requested_at":"t"}`
)

func with(base, extra string) string { return strings.TrimSuffix(base, "}") + "," + extra + "}" }

func holderOf(token, claim string) string {
	sum := sha256.Sum256([]byte(token))
	return `{"agent":"A","since":"s","claim_id":"` + claim + `","proof":"` + hex.EncodeToString(sum[:]) + `"}`
}

func given(control, owner string) *caseFiles {
	c := &caseFiles{fresh: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	if control != "" {
		c.control = []byte(control)
	}
	if owner != "" {
		c.owner = []byte(owner)
	}
	return c
}

func TestRuleRecords(t *testing.T) {
	const note = `{"agent":"A","at":"t","claim_id":"c"}`
	for _, good := range []string{active, paused, with(active, `"ack":null,"confirmation":null`), with(paused, `"ack":`+note), with(active, `"confirmation":`+note+`,"other":1`)} {
		if _, f := given(good, "").workControl(); f != nil {
			t.Error(good, f)
		}
	}
	bad := []string{`[]`, `null`, `1`, `{}`, strings.Replace(active, `"active"`, `"stopped"`, 1), strings.Replace(active, `"active"`, `1`, 1),
		strings.Replace(active, `"direction":"d",`, "", 1), strings.Replace(active, `"d"`, `null`, 1), strings.Replace(active, reqA, reqA[1:], 1),
		strings.Replace(active, reqA, reqA+"a", 1), strings.Replace(active, reqA, strings.ToUpper(reqA), 1), strings.Replace(active, `"`+reqA+`"`, "1", 1), strings.Replace(active, `,"requested_at":"t"`, "", 1)}
	for _, field := range []string{"ack", "confirmation"} {
		for _, v := range []string{`1`, `[]`, `""`, `false`, `{}`, `{"at":"t","claim_id":"c"}`, `{"agent":"A","claim_id":"c"}`, `{"agent":"A","at":"t"}`, `{"agent":"A","at":"t","claim_id":1}`} {
			bad = append(bad, with(active, `"`+field+`":`+v))
		}
	}
	for _, v := range bad {
		if _, f := given(v, "").workControl(); f == nil || !strings.Contains(f.message, "停止・再開の記録が不正") {
			t.Error("accepted", v, f)
		}
	}
	for _, v := range []string{`[]`, `null`, `{}`, `{"agent":"A","since":"s","claim_id":"c"}`, `{"proof":"p","since":"s","claim_id":"c"}`, `{"agent":"A","proof":"p","claim_id":"c"}`, `{"agent":"A","proof":"p","since":"s"}`, `{"agent":1,"proof":"p","since":"s","claim_id":"c"}`} {
		if _, f := given("", v).current(); f == nil || f.kind != "value" {
			t.Error("accepted owner", v, f)
		}
	}
	for _, c := range []*caseFiles{given("{", ""), given("", "{"), {controlTooLarge: true}, {ownerTooLarge: true}, given(with(active, `"x":"`+strings.Repeat("a", maxBytes)+`"`), "")} {
		if v, f := c.controlView(); f == nil || v != nil {
			t.Error("a damaged record has a view")
		}
		for _, op := range []string{"acquire", "release", "resume", "request_pause", "acknowledge_pause", "confirm_direction"} {
			d := *c
			if _, f := d.run(op, map[string]string{"token": "k", "agent": "B", "request_id": reqA}); f == nil && !(op == "request_pause" && d.controlTooLarge == false && string(d.control) == "") {
				t.Error("a damaged record allowed", op)
			}
		}
	}
}

func TestRuleView(t *testing.T) {
	mine := holderOf("k", "c1")
	ack := func(c string) string { return `"ack":{"agent":"A","at":"t","claim_id":"` + c + `"}` }
	conf := func(c string) string {
		return `"resumed_at":"t","confirmation":{"agent":"A","at":"t","claim_id":"` + c + `"}`
	}
	for _, x := range []struct {
		name, control, owner, phase string
		needs                       bool
	}{
		{"untouched", "", "", "active", false},
		{"active", active, mine, "active", false},
		{"paused, free", paused, "", "unassigned", false},
		{"paused, held", paused, mine, "pending", false},
		{"acknowledged", with(paused, ack("c1")), mine, "acknowledged", false},
		{"acknowledged, returned", with(paused, ack("c1")), "", "acknowledged", false},
		{"acknowledged by another claim", with(paused, ack("c0")), mine, "pending", false},
		{"paused again", with(paused, `"resumed_at":"t"`), mine, "pending", false},
		{"resumed, free", with(active, `"resumed_at":"t"`), "", "active", true},
		{"resumed, held", with(active, `"resumed_at":"t"`), mine, "active", true},
		{"confirmed", with(active, conf("c1")), mine, "active", false},
		{"confirmed, returned", with(active, conf("c1")), "", "active", true},
		{"confirmed by another claim", with(active, conf("c0")), mine, "active", true},
	} {
		v, f := given(x.control, x.owner).controlView()
		if f != nil || v["phase"] != x.phase || v["needs_direction_confirmation"] != x.needs {
			t.Error(x.name, v, f)
		}
	}
}

func TestRuleOperations(t *testing.T) {
	mine, other := holderOf("k", "c1"), reqA[1:]+"b"
	resumed := with(active, `"resumed_at":"t"`)
	ack := with(paused, `"ack":{"agent":"A","at":"t","claim_id":"c1"}`)
	for _, x := range []struct {
		name, op, control, owner, token, request string
		ok                                       bool
	}{
		{"acquire", "acquire", "", "", "", "", true},
		{"acquire held", "acquire", active, mine, "k", "", false},
		{"acquire paused", "acquire", paused, "", "", "", false},
		{"pause", "request_pause", "", "", "", "", true},
		{"pause while held", "request_pause", active, mine, "", "", true},
		{"pause twice", "request_pause", paused, "", "", "", false},
		{"acknowledge", "acknowledge_pause", paused, mine, "k", reqA, true},
		{"acknowledge without token", "acknowledge_pause", paused, mine, "", reqA, false},
		{"acknowledge as another", "acknowledge_pause", paused, mine, "x", reqA, false},
		{"acknowledge another request", "acknowledge_pause", paused, mine, "k", other, false},
		{"acknowledge twice", "acknowledge_pause", ack, mine, "k", reqA, false},
		{"acknowledge when active", "acknowledge_pause", active, mine, "k", reqA, false},
		{"resume", "resume", ack, mine, "", reqA, true},
		{"resume free", "resume", paused, "", "", reqA, true},
		{"resume before the holder stopped", "resume", paused, mine, "", reqA, false},
		{"resume another request", "resume", ack, mine, "", other, false},
		{"resume when active", "resume", active, "", "", reqA, false},
		{"confirm", "confirm_direction", resumed, mine, "k", reqA, true},
		{"confirm as another", "confirm_direction", resumed, mine, "x", reqA, false},
		{"confirm without claim", "confirm_direction", resumed, "", "k", reqA, false},
		{"confirm another request", "confirm_direction", resumed, mine, "k", other, false},
		{"confirm without a resume", "confirm_direction", active, mine, "k", reqA, false},
		{"confirm while paused", "confirm_direction", with(paused, `"resumed_at":"t"`), mine, "k", reqA, false},
		{"release", "release", active, mine, "k", "", true},
		{"release as another", "release", active, mine, "x", "", false},
		{"release without token", "release", active, mine, "", "", false},
		{"release nothing", "release", active, "", "k", "", false},
		{"release before stopping", "release", paused, mine, "k", "", false},
		{"release after stopping", "release", ack, mine, "k", "", true},
		{"unknown", "other", active, mine, "k", "", false},
	} {
		c := given(x.control, x.owner)
		v, f := c.run(x.op, map[string]string{"agent": "B", "token": x.token, "request_id": x.request, "direction": "new"})
		if (f == nil) != x.ok || f != nil && (v != nil || c.saved != nil || c.newAgent != "") {
			t.Error(x.name, v, f, c.saved)
			continue
		}
		writes := x.ok && x.op != "acquire" && x.op != "release"
		if writes != (c.encoded != nil) || x.ok && x.op == "acquire" != (c.newAgent == "B") {
			t.Error(x.name, "wrong write")
		}
		if !writes {
			continue
		}
		var saved object
		if json.Unmarshal(c.encoded, &saved) != nil || saved["phase"] != nil || saved["needs_direction_confirmation"] != nil {
			t.Error(x.name, "saved", string(c.encoded))
		}
		want := map[string]string{"request_pause": "pending", "acknowledge_pause": "acknowledged", "resume": "active", "confirm_direction": "active"}[x.op]
		if x.name == "pause" {
			want = "unassigned"
		}
		if v["phase"] != want || x.op == "resume" && saved["direction"] != "new" || x.op == "request_pause" && saved["request_id"] != c.fresh || x.op == "confirm_direction" && v["needs_direction_confirmation"] != false {
			t.Error(x.name, v)
		}
	}
	// An empty direction keeps the one before, and a confirmation is not rewritten.
	c := given(paused, "")
	if v, f := c.run("resume", map[string]string{"request_id": reqA}); f != nil || v["direction"] != "d" {
		t.Error(v, f)
	}
	c = given(with(active, `"resumed_at":"t","confirmation":{"agent":"A","at":"t","claim_id":"c1"}`), mine)
	if _, f := c.run("confirm_direction", map[string]string{"token": "k", "request_id": reqA}); f != nil || c.encoded != nil {
		t.Error("confirmed twice", f)
	}
	if _, f := given("", strings.Replace(mine, `"proof":"`, `"proof":"あ`, 1)).requireOwner("k"); f == nil || f.kind != "type" {
		t.Error(f)
	}
	// The saved record has its own limit.
	c = given("", "")
	if f := c.save(object{"k": strings.Repeat("a", maxBytes-len("{\n  \"k\": \"\"\n}"))}); f != nil || len(c.encoded) != maxBytes {
		t.Error("largest record", f)
	}
	c = given("", "")
	if f := c.save(object{"k": strings.Repeat("a", maxBytes)}); f == nil || c.saved != nil || c.encoded != nil {
		t.Error("too large a record", f)
	}
}

// Each step passes on the first reason it met, not a later one.
func TestRuleFailures(t *testing.T) {
	mine := holderOf("k", "c1")
	resumed := with(active, `"resumed_at":"t"`)
	args := map[string]string{"token": "k", "agent": "B", "request_id": reqA}
	kind := func(name, op string, c *caseFiles, args map[string]string, kind, text string) {
		t.Helper()
		v, f := c.run(op, args)
		if f == nil || f.kind != kind || !strings.Contains(f.message, text) || v != nil || c.encoded != nil {
			t.Error(name, op, v, f)
		}
	}
	for _, op := range []string{"view", "acquire", "resume", "acknowledge_pause", "confirm_direction", "release"} {
		kind("owner", op, given(map[string]string{"acquire": active}[op], "{"), args, "json", "")
	}
	for _, op := range []string{"view", "acquire", "request_pause", "resume", "acknowledge_pause", "confirm_direction", "release"} {
		kind("control", op, given("{", mine), args, "json", "")
	}
	kind("control", "request_pause", given(paused, ""), args, "value", "すでに停止要求")
	kind("control", "acquire", given(paused, ""), args, "value", "停止中")
	kind("owner", "acquire", given(active, mine), args, "value", "A が保持")
	// A stop is kept even when the holder cannot be read.
	stop := given(active, "{")
	if _, f := stop.run("request_pause", args); f == nil || f.kind != "json" || stop.saved["state"] != "paused" || stop.encoded == nil {
		t.Error("the stop was lost", f)
	}

	// The hash of nothing is no proof.
	if _, f := given(active, holderOf("", "c1")).requireOwner(""); f == nil {
		t.Error("an empty token holds the claim")
	}
	// A confirmation by another claim is replaced.
	c := given(with(active, `"resumed_at":"t","confirmation":{"agent":"Z","at":"t","claim_id":"c0"}`), mine)
	if v, f := c.run("confirm_direction", args); f != nil || c.encoded == nil || v["needs_direction_confirmation"] != false {
		t.Error("another confirmation counted", v, f)
	}
	// What cannot be saved changes nothing.
	fill := func(base string) string {
		return with(base, `"x":"`+strings.Repeat("a", maxBytes-len(base)-len(`,"x":""`))+`"`)
	}
	for op, control := range map[string]string{"request_pause": active, "acknowledge_pause": paused, "confirm_direction": resumed} {
		kind("large", op, given(fill(control), mine), args, "value", "保存する記録が200KB")
	}
	kind("large", "resume", given(fill(paused), ""), args, "value", "保存する記録が200KB")
	kind("lone", "request_pause", given(with(active, `"x":"\ud800"`), ""), args, "unicode", "")
	// An escape may end right before the end of the record.
	if b, f := savedJSON(object{"k": "\n"}); f != nil || string(b) != "{\n  \"k\": \"\\n\"\n}" {
		t.Errorf("%q %v", b, f)
	}
	if f := given("", "").save(object{"k": func() {}}); f == nil || !strings.Contains(f.message, "変換に失敗") {
		t.Error(f)
	}
}
