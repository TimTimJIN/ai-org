package turn

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// rest puts one schedule to sleep until the time, so it opens no conversation meanwhile.
func (b *board) rest(rests map[string]row, task, kind string, until int64, why string) (string, error) {
	at := time.Unix(until, 0).In(b.now.Location()).Format("2006-01-02T15:04:05-07:00")
	all := maps.Clone(rests)
	all[task] = row{"kind": kind, "until": until}
	return "REST " + at + " " + why, b.commit(change{b.path("rest.json"), all})
}

func (b *board) begin(session, task, stop string, rests map[string]row) (string, error) {
	if msg, paused := b.beat(false); paused {
		return "PAUSE 停止または保留があります " + msg, nil
	}
	if stop != "" {
		return "PAUSE 2回続けて失敗 " + line([]string{stop}), nil
	}
	usage := row{}
	if b.load(b.path("usage.json"), &usage) != nil || usage == nil {
		return "", invalid
	}
	percent, err1 := number(usage, "percent")
	reset, err2 := number(usage, "reset")
	open, err3 := number(usage, "open")
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", err
	}
	now := timestamp(b.now)
	if now >= reset {
		percent = 0
	}
	most := 70.0
	if now < open {
		most = 90
	}
	if percent >= most {
		return b.rest(rests, task, "limit", int64(reset)+60, fmt.Sprintf("利用枠 %g%%", percent))
	}
	maxTurns := 3
	switch {
	case percent >= 60:
		maxTurns = 1
	case percent >= 40:
		maxTurns = 2
	}
	if len(b.turns) >= maxTurns {
		return b.rest(rests, task, "busy", b.now.Unix()+1800, fmt.Sprintf("作業中 %d件（同時 %d件まで）", len(b.turns), maxTurns))
	}
	gemini := func(r row) bool { return r.str("state") == "ready" && r.str("wait") == "gemini" }
	usable, hidden := !slices.ContainsFunc(b.queue, gemini) || b.usable(b.path("gemini.skip"), b.now), 0
	dirty := false
	queue := change{b.path("queue.json"), b.queue}
	for _, r := range b.queue {
		if lead, ok := r["lead"]; ok && lead != "claude" {
			continue
		}
		item, id, state := r.str("item"), r.str("case"), r.str("state")
		if state != "ready" && state != "autopilot" || b.held(id) {
			continue
		}
		if find(b.turns, "case", id) >= 0 || find(b.turns, "area", r.area()) >= 0 || state == "autopilot" && !b.finished(r) {
			continue
		}
		if gemini(r) && !usable {
			hidden++
			continue
		}
		var tries int64
		if v, ok := r["tries"]; ok {
			n, _ := v.(json.Number)
			var err error
			tries, err = n.Int64()
			if err != nil || tries < 0 || tries == 1<<63-1 {
				return "", invalid
			}
		}
		dirty = true
		r["tries"] = tries + 1
		if tries >= 2 {
			r["state"] = "user"
			r["next"] = "2回続けて途中で終わった。原因の確認が要る。" + r.str("next")
			continue
		}
		b.turns = append(b.turns, row{"session": session, "task": task, "at": timestamp(b.now), "start": b.now.Format("2006-01-02 15:04"), "item": item, "case": id, "area": r.area()})
		out, err := encode(r, false)
		if err != nil {
			return "", err
		}
		return "GO " + strings.TrimSpace(string(out)), b.commit(queue, change{b.path("turn.json"), b.turns})
	}
	if dirty {
		if err := b.commit(queue); err != nil {
			return "", err
		}
	}
	if hidden > 0 {
		return b.rest(rests, task, "busy", b.now.Unix()+1800, fmt.Sprintf("Gemini アプリに送れないため %d件待ち", hidden))
	}
	waiting := len(b.turns) > 0
	var users, held []string
	for _, r := range b.queue {
		state, stopped := r.str("state"), b.held(r.str("case"))
		waiting = waiting || state == "autopilot" && !stopped
		if state == "user" {
			users = append(users, r.str("item")+" "+first(r.str("next"), 60))
		}
		if state != "done" && stopped {
			held = append(held, r.str("item"))
		}
	}
	if waiting {
		return b.rest(rests, task, "busy", b.now.Unix()+1800, "並行できる案件なし")
	}
	return "PAUSE 進められる案件なし。利用者待ち: " + list(users) + "。保留中: " + list(held), nil
}
func list(items []string) string {
	if len(items) == 0 {
		return "なし"
	}
	return strings.Join(items, " / ")
}
