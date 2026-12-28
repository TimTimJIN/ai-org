package turn

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type row map[string]any

func (r row) str(k string) string { s, _ := r[k].(string); return s }
func (r row) area() string {
	if _, ok := r["area"]; !ok {
		return r.str("item")
	}
	return r.str("area")
}
func find(rows []row, key, value string) int {
	for i, r := range rows {
		if r.str(key) == value {
			return i
		}
	}
	return -1
}
func timestamp(t time.Time) float64 { return float64(t.Unix()) + float64(t.Nanosecond())/1e9 }

// parse reads the common ISO forms that Python's fromisoformat reads.
func parse(s string, zone *time.Location) (time.Time, error) {
	s = strings.Replace(s, " ", "T", 1)
	for _, layout := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, zone); err == nil {
			return t, nil
		}
	}
	return time.Time{}, invalid
}
func line(args []string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(strings.Join(args, " "))
}

type board struct {
	Config
	files
	now          time.Time
	queue, turns []row
	lost         []row
	waiting      []change // saved with the next commit
}

func (b *board) path(name string) string { return filepath.Join(b.dir(), name) }
func (b *board) held(id string) bool     { return b.exists(b.hold(id)) || b.exists(b.stop(id)) }

func (b *board) beat(force bool) (string, bool) {
	paths := []string{
		filepath.Join(b.Local, "claude-lead", "STOP"),
		filepath.Join(b.Local, "codex-watch", b.CodexHold+".hold"),
		filepath.Join(b.Data, "autopilot", "STOP"),
		b.hold(b.RootCase), b.hold(b.ChildCase),
		b.stop(b.RootCase), b.stop(b.ChildCase),
	}
	stops := []string{}
	global := force
	for i, p := range paths {
		if b.exists(p) {
			stops = append(stops, filepath.ToSlash(p))
			if i != 4 && i != 6 {
				global = true
			}
		}
	}
	status := "ACTIVE"
	if force || len(stops) > 0 {
		status = "PAUSED"
	}
	data := fmt.Sprintf("status = %q\ntarget_thread_id = %q\n", status, b.Thread)
	path := b.lease()
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return "PAUSED beat failed", true
	}
	tmp, err := stage(path, []byte(data))
	if err != nil {
		return "PAUSED beat failed", true
	}
	defer os.Remove(tmp)
	if b.rename(tmp, path) != nil {
		return "PAUSED beat failed", true
	}
	clock := b.now.Format("15:04:05")
	if global {
		list, _ := encode(stops, false)
		return "PAUSED " + clock + " " + strings.TrimSpace(string(list)), true
	}
	return "ACTIVE " + clock, false
}

func Run(cfg Config, now time.Time, args []string) (string, int) {
	return disk().run(cfg, now, args)
}
func (f files) run(cfg Config, now time.Time, args []string) (string, int) {
	if !cfg.valid() || len(args) == 0 {
		return "ERROR 設定または引数が不正です\n", 1
	}
	b := board{Config: cfg, files: f, now: now}
	if args[0] == "pause" && len(args) == 1 {
		s, _ := b.beat(true)
		return s + "\n", 0
	}
	if len(args) < 2 || args[1] == "" || args[0] == "pause" {
		return "ERROR 引数が不正です\n", 1
	}
	task := cfg.Schedules[0].Name
	if len(args) > 2 && (args[0] == "begin" || args[0] == "cron" || args[0] == "paused") {
		task = args[2]
	}
	if cfg.schedule(task) < 0 {
		return "WAIT 知らない定期実行 " + line([]string{task}) + "\n", 0
	}
	if os.MkdirAll(cfg.dir(), 0700) != nil {
		return "ERROR 順番表を開けません\n", 1
	}
	lock := f.lock(b.path("turn.break"))
	if lock == nil {
		s := "WAIT 順番表が使用中\n"
		if rests, err := b.rests(); err == nil {
			if r, ok := rests[task]; ok {
				s = b.cron(map[string]row{task: r}, always) + s
			}
		}
		return s, 1
	}
	defer lock.Close()
	if b.readBoard() != nil {
		return "ERROR 順番表を読めません\n", 1
	}
	out, err := b.command(args, task)
	if err != nil {
		return "ERROR 命令を処理できません\n", 1
	}
	return out + "\n", 0
}

func (b *board) readBoard() error {
	b.queue = []row{}
	if b.load(b.path("queue.json"), &b.queue) != nil || b.queue == nil {
		return invalid
	}
	for _, r := range b.queue {
		if !caseID.MatchString(r.str("case")) || r.str("item") == "" || r.str("state") == "" {
			return invalid
		}
		for _, k := range []string{"area", "lead", "next", "since"} {
			if v, ok := r[k]; ok {
				if _, ok := v.(string); !ok {
					return invalid
				}
			}
		}
	}
	var raw json.RawMessage
	if err := b.load(b.path("turn.json"), &raw); err != nil {
		return err
	}
	b.turns = []row{}
	if len(raw) == 0 {
		return nil
	}
	var rows []row
	if raw[0] == '{' {
		var old row
		if decode(raw, &old) != nil || old.str("item") == "" {
			return invalid
		}
		i := find(b.queue, "item", old.str("item"))
		if i < 0 {
			return nil
		}
		old["case"], old["area"] = b.queue[i]["case"], b.queue[i].area()
		rows = []row{old}
	} else if decode(raw, &rows) != nil || rows == nil {
		return invalid
	}
	for _, r := range rows {
		n, ok := r["at"].(json.Number)
		at, err := n.Float64()
		if !ok || err != nil || r.str("session") == "" || r.str("item") == "" || !caseID.MatchString(r.str("case")) {
			return invalid
		}
		if timestamp(b.now)-at >= 1800 {
			b.lost = append(b.lost, r)
			continue
		}
		if r.str("start") == "" {
			r["start"] = time.Unix(int64(at), 0).In(b.now.Location()).Format("2006-01-02 15:04")
		}
		b.turns = append(b.turns, r)
	}
	return nil
}

func (b *board) command(a []string, task string) (string, error) {
	if err := b.dropLost(); err != nil {
		return "", err
	}
	session := a[1]
	mine := find(b.turns, "session", session)
	switch a[0] {
	case "paused":
		fails, err := b.fails()
		if err != nil {
			return "", err
		}
		if !slices.Contains(fails.Paused, task) {
			fails.Paused = append(fails.Paused, task)
			slices.Sort(fails.Paused)
		}
		fails.Left = without(fails.Left, task)
		return "paused", b.commit(change{b.path("fails.json"), fails})
	case "cron":
		rests, err := b.rests()
		if err != nil {
			return "", err
		}
		delete(rests, task)
		return "cron", b.commit(change{b.path("rest.json"), rests})
	case "begin":
		if mine >= 0 {
			return "WAIT すでに担当中", nil
		}
		return b.start(session, task)
	}
	if mine < 0 {
		return "WAIT この会話の番ではない", nil
	}
	r := b.turns[mine]
	switch a[0] {
	case "measure":
		return b.markPart(r, a[2:])
	case "beat":
		s, _ := b.beat(false)
		if b.held(r.str("case")) {
			s = "PAUSED この案件は停止または保留中"
		}
		r["at"] = timestamp(b.now)
		return s, b.save("", nil, change{b.path("turn.json"), b.turns})
	case "limit":
		if len(a) != 4 {
			return "", invalid
		}
		p, err := strconv.Atoi(a[2])
		if err != nil {
			return "", err
		}
		reset, err := parse(a[3], b.now.Location())
		if err != nil {
			return "", err
		}
		u := row{}
		path := b.path("usage.json")
		if b.load(path, &u) != nil || u == nil {
			return "", invalid
		}
		open, err := number(u, "open")
		if err != nil {
			return "", err
		}
		out := fmt.Sprint("limit ", p)
		if timestamp(b.now) < open {
			out += " 許可：" + time.Unix(int64(open), 0).In(b.now.Location()).Format("01/02 15:04") + " までは、70%以上でも90%未満なら通常どおり進めてよい（利用者の指示）"
		}
		return out, b.save("", nil, change{path, row{"percent": p, "reset": timestamp(reset), "open": open}})
	case "set":
		if len(a) < 4 {
			return "", invalid
		}
		switch a[3] {
		case "ready", "autopilot", "done", "user", "blocked":
		default:
			return "", invalid
		}
		i := find(b.queue, "item", a[2])
		if i < 0 {
			return "", invalid
		}
		q := b.queue[i]
		for j, owner := range b.turns {
			if j != mine && (owner.str("item") == a[2] || owner.str("case") == q.str("case")) {
				return "WAIT 別の会話が担当中", nil
			}
		}
		q["state"], q["tries"], q["since"] = a[3], 0, b.now.Format("2006-01-02T15:04:05")
		delete(q, "wait")
		if len(a) == 6 && a[5] == "gemini" {
			q["wait"], a = "gemini", a[:5]
		}
		if len(a) > 4 {
			q["next"] = line(a[4:])
		}
		b.queue = append(append(b.queue[:i], b.queue[i+1:]...), q)
		return "set " + a[2] + " " + a[3], b.save("", nil, change{b.path("queue.json"), b.queue})
	case "end":
		state := ""
		item := r.str("item")
		if i := find(b.queue, "item", item); i >= 0 {
			state = b.queue[i].str("state")
		}
		start, end, summary := r.str("start"), b.now.Format("15:04"), line(a[2:])
		log := row{"start": start, "end": end, "item": item, "state": state, "summary": summary}
		b.turns = append(b.turns[:mine], b.turns[mine+1:]...)
		out := fmt.Sprintf("LOG - %s〜%s **%s**（%s）%s", start, end, item, state, summary)
		rests, err := b.rests()
		if err != nil {
			return "", err
		}
		out = b.cron(rests, func(r row) bool { return r.str("kind") == "busy" }) + out
		fails, err := b.fails()
		if err != nil {
			return "", err
		}
		bad := ""
		if strings.HasPrefix(summary, "失敗") {
			bad = item + "：" + first(summary, 80)
		}
		fails.ran(b.task(r), bad)
		changes := []change{{b.path("fails.json"), fails}}
		if strings.HasPrefix(summary, "利用枠") {
			for _, q := range b.queue {
				if q.str("item") == item {
					q["tries"] = 0
				}
			}
			changes = append(changes, change{b.path("queue.json"), b.queue})
		}
		changes, err = b.finishParts(r, state == "done", changes)
		if err != nil {
			return "", err
		}
		return out, b.save(b.path("runlog.jsonl"), log, append(changes, change{b.path("turn.json"), b.turns})...)
	}
	return "unknown command", nil
}

// dropLost records the turns that ran out as failures.
func (b *board) dropLost() error {
	if len(b.lost) == 0 {
		return nil
	}
	fails, err := b.fails()
	if err != nil {
		return err
	}
	for _, r := range b.lost {
		fails.ran(b.task(r), r.str("item")+"：途中で終わった")
	}
	return b.commit(change{b.path("fails.json"), fails}, change{b.path("turn.json"), b.turns})
}

// number reads a number; a missing one is 0.
func number(r row, key string) (float64, error) {
	v, ok := r[key]
	if !ok {
		return 0, nil
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, invalid
	}
	return n.Float64()
}

func first(s string, n int) string {
	r := []rune(s)
	return string(r[:min(n, len(r))])
}

func (b *board) finished(r row) bool {
	since := r.str("since")
	if t, err := parse(since, b.now.Location()); err == nil && b.now.Sub(t) > 5*time.Hour {
		return true
	}
	data, err := b.read(filepath.Join(b.Data, "cases", r.str("case"), "autopilot.jsonl"))
	if err != nil {
		return false
	}
	data = bytes.TrimRight(data, "\r\n")
	var last row
	return decode(data[bytes.LastIndexByte(data, '\n')+1:], &last) == nil && last.str("event") == "end" && last.str("at") != "" && last.str("at") >= since
}
