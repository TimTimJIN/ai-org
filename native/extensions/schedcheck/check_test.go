package schedcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	parent = "case-00000000000000000000000000000000"
	child  = "case-11111111111111111111111111111111"
	one    = "ai-org-next-case"
	two    = "ai-org-next-case-2"
)

type object = map[string]any

func id(n int) string { return fmt.Sprintf("case-%032x", n+16) }

// board makes a folder like the real one. Nothing outside of it is touched.
func board(t *testing.T, files object) (Config, string) {
	t.Helper()
	root := t.TempDir()
	raw, _ := json.Marshal(object{
		"data": filepath.Join(root, "data"), "local": filepath.Join(root, "local"), "root_case": parent, "child_case": child,
		"codex_hold": "00000000-0000-0000-0000-000000000000", "thread": "00000000-0000-0000-0000-000000000000",
		"schedules": []object{{"name": one, "cron": "*/5 * * * *"}, {"name": two, "cron": "2-59/5 * * * *"}},
	})
	path := filepath.Join(root, "config.json")
	write(t, path, raw)
	c, err := ReadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range files {
		raw, ok := v.(string)
		if !ok {
			b, _ := json.Marshal(v)
			raw = string(b)
		}
		where := filepath.Join(c.Folder(), name)
		if strings.Contains(name, "/") {
			where = filepath.Join(root, name)
		}
		write(t, where, []byte(raw))
	}
	return c, path
}

func write(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, raw, 0600)); err != nil {
		t.Fatal(err)
	}
}

func order(n int, state string, more ...any) object {
	o := object{"item": fmt.Sprint("X-", n), "case": id(n), "area": fmt.Sprint("a", n), "lead": "claude", "state": state, "next": "n", "tries": 0}
	for i := 0; i < len(more); i += 2 {
		o[more[i].(string)] = more[i+1]
	}
	return o
}

func turnOf(n int, ago time.Duration) object {
	return object{"session": fmt.Sprint("s", n), "task": one, "at": float64(time.Now().Add(-ago).UnixMilli()) / 1000, "item": fmt.Sprint("X-", n), "case": id(n), "area": fmt.Sprint("a", n)}
}

func closed() (bool, error) { return false, nil }

func soon(d time.Duration) float64 { return float64(time.Now().Add(d).Unix()) }

func TestVerdicts(t *testing.T) {
	ready := []object{order(1, "ready")}
	old := time.Now().Add(-6 * time.Hour).Format("2006-01-02T15:04:05")
	fresh := time.Now().Add(-time.Hour).Format("2006-01-02T15:04:05")
	for _, x := range []struct {
		name                string
		files               object
		first, second, code string // The verdicts of both schedules and of Codex.
		reason              string
		launch, launch2     bool
	}{
		{"one case", object{"queue.json": ready}, Go, Go, Unknown, "ready", true, false},
		{"two cases", object{"queue.json": []object{order(1, "ready"), order(2, "ready")}}, Go, Go, Unknown, "ready", true, true},
		{"two of one area", object{"queue.json": []object{order(1, "ready"), order(2, "ready", "area", "a1")}}, Go, Go, Unknown, "ready", true, false},
		{"beside a turn", object{"queue.json": []object{order(1, "ready"), order(2, "ready")}, "turn.json": []object{turnOf(1, 0)}}, Go, Go, Unknown, "ready", true, true},
		{"same case busy", object{"queue.json": ready, "turn.json": []object{turnOf(1, 0)}}, Wait, Wait, Unknown, "busy", false, false},
		{"limit", object{"queue.json": ready, "usage.json": object{"percent": 70, "reset": soon(time.Hour)}}, Wait, Wait, Unknown, "limit", false, false},
		{"limit allowed", object{"queue.json": ready, "usage.json": object{"percent": 89, "reset": soon(time.Hour), "open": soon(time.Hour)}}, Go, Go, Unknown, "ready", true, false},
		{"limit 90", object{"queue.json": ready, "usage.json": object{"percent": 90, "reset": soon(time.Hour), "open": soon(time.Hour)}}, Wait, Wait, Unknown, "limit", false, false},
		{"limit over", object{"queue.json": ready, "usage.json": object{"percent": 95, "reset": soon(-time.Hour)}}, Go, Go, Unknown, "ready", true, false},
		{"slots", object{"queue.json": []object{order(1, "ready"), order(2, "ready")}, "turn.json": []object{turnOf(1, 0)}, "usage.json": object{"percent": 60, "reset": soon(time.Hour)}}, Wait, Wait, Unknown, "slots", false, false},
		{"two turns under 40", object{"queue.json": []object{order(1, "ready")}, "turn.json": []object{turnOf(2, 0), turnOf(3, 0)}, "usage.json": object{"percent": 39, "reset": soon(time.Hour)}}, Go, Go, Unknown, "ready", true, true},
		{"two turns at 40", object{"queue.json": []object{order(1, "ready")}, "turn.json": []object{turnOf(2, 0), turnOf(3, 0)}, "usage.json": object{"percent": 40, "reset": soon(time.Hour)}}, Wait, Wait, Unknown, "slots", false, false},
		{"blocked only", object{"queue.json": []object{order(1, "blocked"), order(2, "user")}}, Hold, Hold, Unknown, "no_candidate", false, false},
		{"held", object{"queue.json": ready, "data/autopilot/holds/" + id(1) + ".json": "{}"}, Hold, Hold, Unknown, "no_candidate", false, false},
		{"stopped", object{"queue.json": ready, "data/autopilot/STOP": ""}, Hold, Hold, Hold, "stop", false, false},
		{"stop of the child case", object{"queue.json": ready, "data/cases/" + child + "/relay/STOP": ""}, Go, Go, Unknown, "ready", true, false},
		{"failures", object{"queue.json": ready, "fails.json": object{"runs": []object{}, "stop": "a / b", "paused": []string{two}}}, Hold, Go, Unknown, "failures", false, false},
		{"order runs", object{"queue.json": []object{order(1, "autopilot", "since", fresh)}}, Wait, Wait, Unknown, "autopilot", false, false},
		{"order without a time", object{"queue.json": []object{order(1, "autopilot")}}, Unknown, Unknown, Unknown, "autopilot_no_deadline", true, true},
		{"order silent", object{"queue.json": []object{order(1, "autopilot", "since", old)}}, Go, Go, Unknown, "ready", true, false},
		{"gemini closed", object{"queue.json": []object{order(1, "ready", "wait", "gemini")}}, Unknown, Unknown, Unknown, "gemini_no_deadline", true, true},
		{"gemini just failed", object{"queue.json": []object{order(1, "ready", "wait", "gemini")}, "gemini.skip": ""}, Wait, Wait, Unknown, "gemini", false, false},
		{"broken twice", object{"queue.json": []object{order(1, "ready", "tries", 2)}}, Hold, Hold, Unknown, "no_candidate", false, false},
		{"for codex", object{"queue.json": []object{order(1, "ready", "lead", "codex")}}, Hold, Hold, Go, "no_candidate", false, false},
		{"empty list", object{"queue.json": []object{}}, Hold, Hold, Unknown, "no_candidate", false, false},
		{"no list", object{}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null list", object{"queue.json": "null"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null row", object{"queue.json": "[null]"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null area", object{"queue.json": []object{order(1, "ready", "area", nil)}}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null turns", object{"queue.json": ready, "turn.json": "null"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null usage", object{"queue.json": ready, "usage.json": " null\n"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null failures", object{"queue.json": ready, "fails.json": "null"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"failures without a list", object{"queue.json": ready, "fails.json": "{}"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null percent", object{"queue.json": ready, "usage.json": `{"percent":null,"reset":1,"open":1}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null reset", object{"queue.json": ready, "usage.json": `{"percent":1,"reset":null,"open":1}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null open", object{"queue.json": ready, "usage.json": `{"percent":1,"reset":1,"open":null}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null result", object{"queue.json": ready, "fails.json": `{"runs":[null],"stop":"","paused":[]}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"result without its kind", object{"queue.json": ready, "fails.json": `{"runs":[{"task":"a"}],"stop":"","paused":[]}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null pause", object{"queue.json": ready, "fails.json": `{"runs":[],"stop":"","paused":[null]}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null stop", object{"queue.json": ready, "fails.json": `{"runs":[],"stop":null,"paused":[]}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"null owner", object{"queue.json": ready, "data/cases/" + parent + "/.editing/owner.json": `{"agent":null}`}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"broken list", object{"queue.json": "[{"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"broken usage", object{"queue.json": ready, "usage.json": "x"}, Unknown, Unknown, Unknown, "check_failed", true, true},
		{"foreign case name", object{"queue.json": []object{order(1, "ready", "case", "../x")}}, Unknown, Unknown, Unknown, "check_failed", true, true},
	} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			c, _ := board(t, x.files)
			r := Check(c, time.Now, closed)
			a, b, code := r.Verdicts[0], r.Verdicts[1], r.Verdicts[2]
			if a.Verdict != x.first || b.Verdict != x.second || code.Verdict != x.code || a.Reason != x.reason || a.Launch != x.launch || b.Launch != x.launch2 {
				t.Fatalf("%+v", r)
			}
			for _, v := range r.Verdicts {
				if (v.Verdict == Wait) != (v.Until != nil) || v.Until != nil && (!v.Until.After(r.At) || v.Recheck.After(r.At.Add(recheck+time.Second)) || v.Recheck.After(*v.Until)) {
					t.Fatalf("a wait needs a clear end: %+v", v)
				}
				if v.Verdict == Unknown && !v.Launch {
					t.Fatalf("unknown must start as before: %+v", v)
				}
			}
		})
	}
}

func TestCheckFailsOpen(t *testing.T) {
	c, _ := board(t, object{"queue.json": []object{order(1, "ready", "wait", "gemini")}})
	r := Check(c, time.Now, func() (bool, error) { panic("x") })
	if r.Error != "panic" || len(r.Verdicts) != 3 || r.Verdicts[0].Verdict != Unknown || !r.Verdicts[0].Launch {
		t.Fatalf("%+v", r)
	}
	n := 0 // The list changes during every reading.
	r = Check(c, time.Now, func() (bool, error) {
		n++
		write(t, filepath.Join(c.Folder(), "turn.json"), []byte("[]"+strings.Repeat(" ", n)))
		return true, nil
	})
	if r.Error != "changing" || n != 4 || r.Verdicts[0].Verdict != Unknown {
		t.Fatalf("%+v %d", r, n)
	}
}

// The review: the turn command knows a key only in its own form, so another form
// tells nobody what it would do.
func TestBoardWithAnotherFormOfAKey(t *testing.T) {
	ready := order(1, "ready")
	for _, x := range []struct{ name, text string }{
		{"queue.json", `"Lead":"codex"`}, {"queue.json", `"Tries":2`}, {"queue.json", `"Area":"a"`}, {"queue.json", `"Wait":"gemini"`}, {"queue.json", `"\u0057ait":"gemini"`}, {"queue.json", `"\u017fince":"x"`},
		{"queue.json", `"next":5`}, {"queue.json", "\"next\":\"\xff\""}, {"queue.json", `"tries":9223372036854775807`},
		{"usage.json", `"Percent":99`}, {"usage.json", `"open":1e300`}, {"usage.json", `"reset":1e300`}, {"usage.json", `"reset":-1e300`},
		{"fails.json", `"Stop":"x","runs":[],"paused":[]`}, {"fails.json", `"stop":"","runs":[],"paused":[],"left":5`}, {"fails.json", `"stop":"","runs":[],"paused":[],"why":[]`}, {"fails.json", `"stop":"","runs":[],"paused":[],"left":null`},
		{"rest.json", `"a":5`}, {"rest.json", `"a":null`}, {"rest.json", `"Kind":"limit"`},
		{"data/cases/" + parent + "/.editing/owner.json", `"Agent":"Codex"`},
	} {
		raw, _ := json.Marshal(ready)
		text := "{" + x.text + "}"
		if x.name == "queue.json" {
			lost := object{}
			for k, v := range ready {
				if !strings.HasPrefix(x.text, `"`+k) && !strings.EqualFold(k, "lead") {
					lost[k] = v
				}
			}
			raw, _ = json.Marshal(lost)
			text = strings.Replace(string(raw), "{", "{"+x.text+",", 1)
		}
		files := object{"queue.json": "[" + string(raw) + "]"}
		if x.name == "queue.json" {
			text = "[" + text + "]"
		}
		files[x.name] = text
		c, _ := board(t, files)
		if r := Check(c, time.Now, closed); r.Error != "unreadable" || !r.Verdicts[0].Launch {
			t.Errorf("%s %s: %+v", x.name, x.text, r)
		}
	}
	for name, turn := range map[string]string{"another form": `"Area":"a1"`, "far away": `"area":"a1","at":1e300`} {
		raw, _ := json.Marshal(turnOf(2, 0))
		text := strings.Replace(string(raw), `"area":"a2"`, turn, 1)
		if name == "far away" {
			text = text[:strings.Index(text, `"at":1`)] + text[strings.Index(text, `"case"`):]
		}
		c, _ := board(t, object{"queue.json": []object{ready}, "turn.json": "[" + text + "]"})
		if r := Check(c, time.Now, closed); r.Error != "unreadable" {
			t.Errorf("%s: %s %+v", name, text, r)
		}
	}
	// A turn without an area holds none, and one of an old failure is forgotten after 20 runs.
	bare := turnOf(2, 0)
	delete(bare, "area")
	c, _ := board(t, object{"queue.json": []object{order(1, "ready", "area", "X-2")}, "turn.json": []object{bare}})
	if v := Check(c, time.Now, closed).Verdicts[0]; v.Verdict != Go {
		t.Errorf("%+v", v)
	}
	runs := []object{{"task": one, "bad": "x"}}
	for range 19 {
		runs = append(runs, object{"task": two, "bad": ""})
	}
	c, _ = board(t, object{"queue.json": []object{ready}, "turn.json": []object{turnOf(1, time.Hour)}, "fails.json": object{"runs": runs, "stop": "", "paused": []string{}}})
	if v := Check(c, time.Now, closed).Verdicts[0]; v.Verdict != Go {
		t.Errorf("%+v", v)
	}
	// Only the row that broke twice goes to the user, not another one of its name.
	c, _ = board(t, object{"queue.json": []object{order(1, "ready", "tries", 2), order(2, "autopilot", "item", "X-1", "since", time.Now().Format("2006-01-02T15:04:05"))}})
	if v := Check(c, time.Now, closed).Verdicts[0]; v.Verdict != Wait {
		t.Errorf("%+v", v)
	}
}

// A key twice in any file of the board may hide work, so nothing is held back.
func TestBoardWithAKeyTwice(t *testing.T) {
	const end = `{"event":"start","event":"end","at":"2999-01-01T00:00:00Z"}`
	for name, text := range map[string]string{"queue.json": `[{"item":"a","item":"b"}]`, "turn.json": `[{"at":1,"At":2}]`, "usage.json": `{"percent":1,"percent":99}`, "fails.json": `{"stop":"","stop":"x"}`, "data/cases/" + id(1) + "/autopilot.jsonl": end} {
		files := object{"queue.json": []object{order(1, "autopilot")}}
		if name != "queue.json" {
			files[name] = text
		}
		c, _ := board(t, files)
		if name == "queue.json" {
			write(t, filepath.Join(c.Folder(), name), []byte(text))
		}
		if r := Check(c, time.Now, closed); r.Error != "unreadable" || !r.Verdicts[0].Launch {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestGeminiUnchecked(t *testing.T) {
	failed := func() (bool, error) { return true, errors.New("x") }
	waits := order(1, "ready", "wait", "gemini")
	for _, x := range []struct {
		files  object
		reason string
	}{
		{object{"queue.json": []object{waits}}, "gemini_unchecked"},
		{object{"queue.json": []object{order(2, "ready"), waits}}, "gemini_unchecked"},
		{object{"queue.json": []object{waits}, "data/autopilot/STOP": ""}, "stop"},
	} {
		c, _ := board(t, x.files)
		v := Check(c, time.Now, failed).Verdicts[0]
		if v.Reason != x.reason || (v.Verdict == Unknown) != (x.reason == "gemini_unchecked") || v.Launch != (v.Verdict == Unknown) {
			t.Fatalf("%+v", v)
		}
	}
}

func TestKey(t *testing.T) {
	c, _ := board(t, object{"queue.json": []object{order(1, "ready")}, "turn.json": []object{turnOf(1, time.Minute)}})
	key := func() string { return Check(c, time.Now, closed).Verdicts[0].Key }
	before := key()
	beat, _ := json.Marshal([]object{turnOf(1, 0)})
	write(t, filepath.Join(c.Folder(), "turn.json"), beat)
	if key() != before {
		t.Fatal("a sign of life is no change")
	}
	write(t, filepath.Join(c.Folder(), "turn.json"), []byte("[]"))
	if key() == before {
		t.Fatal("the end of a turn is a change")
	}
}

// TestAgainstTurn compares with the real turn command on random boards in
// temporary folders. Set SCHEDCHECK_TURN to its path to run it.
func TestAgainstTurn(t *testing.T) {
	turn := os.Getenv("SCHEDCHECK_TURN")
	if turn == "" {
		t.Log("SCHEDCHECK_TURN is not set, so the real command was not compared")
		return
	}
	pick := func(r *rand.Rand, v ...any) any { return v[r.Intn(len(v))] }
	// change leaves a key out, or writes one in another case.
	change := func(r *rand.Rand, o object, keys ...any) (odd bool) {
		if len(keys) == 0 || r.Intn(4) > 0 {
			return false
		}
		k := pick(r, keys...).(string)
		v, ok := o[k]
		if !ok {
			return false
		}
		delete(o, k)
		if odd = r.Intn(4) == 0; odd {
			o[strings.ToUpper(k[:1])+k[1:]] = v
		}
		return
	}
	for n := range 600 {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(int64(n)))
			files := object{}
			queue := []object{}
			odd := false // A key in another case: UNKNOWN is right then.
			for i := range r.Intn(5) {
				since := time.Now().Add(-pick(r, time.Hour, 6*time.Hour).(time.Duration)).Format("2006-01-02T15:04:05")
				o := order(i, pick(r, "ready", "ready", "autopilot", "user", "blocked", "done").(string), "since", since, "tries", r.Intn(4), "lead", pick(r, "claude", "claude", "codex"), "area", fmt.Sprint("a", r.Intn(4)))
				if r.Intn(5) == 0 {
					o["wait"] = "gemini"
				}
				if r.Intn(4) == 0 {
					files["data/autopilot/holds/"+id(i)+".json"] = "{}"
				}
				if r.Intn(4) == 0 {
					files["data/cases/"+id(i)+"/autopilot.jsonl"] = fmt.Sprintf("{\"event\":%q,\"at\":%q}\n", pick(r, "end", "start"), time.Now().Format(time.RFC3339))
				}
				odd = change(r, o, "area", "lead", "tries", "wait", "since", "next") || odd
				queue = append(queue, o)
			}
			files["queue.json"] = queue
			files["gemini.skip"] = "" // Both sides then agree without looking at the programs.
			turns := []object{}
			for range r.Intn(3) {
				x := turnOf(r.Intn(6), pick(r, time.Minute, time.Minute, time.Hour).(time.Duration))
				x["task"] = pick(r, one, two)
				odd = change(r, x, "area", "task") || odd
				turns = append(turns, x)
			}
			files["turn.json"] = turns
			files["usage.json"] = object{"percent": pick(r, 0, 39, 40, 60, 69, 70, 89, 90), "reset": soon(pick(r, time.Hour, time.Hour, -time.Hour).(time.Duration)), "open": soon(pick(r, time.Hour, -time.Hour).(time.Duration))}
			odd = change(r, files["usage.json"].(object), "percent", "reset", "open") || odd
			if r.Intn(4) == 0 {
				files["rest.json"] = object{pick(r, one, two).(string): object{"kind": "busy", "until": 1}}
			}
			if r.Intn(2) == 0 {
				runs := []object{}
				for range pick(r, 1, 1, 2, 20).(int) {
					runs = append(runs, object{"task": pick(r, one, two), "bad": ""})
				}
				runs[r.Intn(len(runs))]["bad"] = pick(r, "", "x")
				files["fails.json"] = object{"runs": runs, "stop": pick(r, "", "", "s"), "paused": pick(r, []string{}, []string{one}, []string{two}), "left": pick(r, []string{}, []string{one})}
			}
			if r.Intn(12) == 0 {
				files[pick(r, "data/autopilot/STOP", "local/claude-lead/STOP", "data/cases/"+parent+"/relay/STOP", "data/cases/"+child+"/relay/STOP").(string)] = ""
			}
			i := r.Intn(2)
			c, config := board(t, files)
			said := Check(c, time.Now, closed)
			out, _ := exec.Command(turn, "--config", config, "begin", "me", c.Schedules[i].Name).Output()
			real, item := outcome(string(out))
			v := said.Verdicts[i]
			if v.Verdict == Unknown && said.Error == "" && real == Wait {
				return // No recorded end, so it does not promise a wait.
			}
			if odd && v.Verdict == Unknown && said.Error == "unreadable" {
				return
			}
			if real == "" || v.Verdict != real || v.Item != item {
				t.Fatalf("said %+v, real %q\n%v", v, out, files)
			}
		})
	}
}

func TestReadConfigNames(t *testing.T) {
	_, path := board(t, nil)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`[null]`, `[]`, `[{"name":"","cron":"* * * * *"}]`, `[{"name":"a","cron":"* * * * *"},{"name":"a","cron":"* * * * *"}]`, `[{"name":"codex","cron":"* * * * *"}]`, `[{"name":"a"}]`, `[{"name":"a","cron":"x"}]`, `[{"name":"A","cron":"* * * * *"}]`, `[{"Name":"a","cron":"* * * * *"}]`, `[{"name":"a","cron":"* * * * *","x":1}]`} {
		var o object
		json.Unmarshal(raw, &o)
		o["schedules"] = json.RawMessage(bad)
		b, _ := json.Marshal(o)
		write(t, path, b)
		if _, err := ReadConfig(path); err == nil {
			t.Fatal(bad)
		}
	}
	write(t, path, []byte(strings.Replace(string(raw), "{", `{"Data":"C:/x",`, 1)))
	if _, err := ReadConfig(path); err == nil {
		t.Fatal("a key twice")
	}
	for _, x := range [][2]string{{`"data"`, `"Data"`}, {`"thread"`, `"x"`}, {`"thread":"0`, `"thread":"x`}, {`"codex_hold":"0`, `"codex_hold":"x`}, {`{`, `{"x":1,`}} {
		text := strings.Replace(string(raw), x[0], x[1], 1)
		write(t, path, []byte(text))
		if _, err := ReadConfig(path); err == nil || text == string(raw) {
			t.Error(x)
		}
	}
	write(t, path, raw)
	if _, err := ReadConfig(path); err != nil {
		t.Error(err)
	}
}
