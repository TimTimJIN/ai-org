// Package progress turns the records of ai-org and of the AI tools into one
// report. It never writes, calls a model, or changes stops, holds or edit rights.
package progress

import (
	"ai-org/native/internal/allocate"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	tokenDays    = 7
	recentShown  = 5
	matchBefore  = 5 * time.Minute // A session starts this long before its turn at most.
	unusedCalls  = 10              // A session without a logged turn and with fewer calls did no work.
	unusedSilent = 30 * time.Minute
)

type parsed struct {
	size    int64
	changed time.Time
	calls   []Call
	points  []point // Of Codex, to join the files of one session.
	cwd     string
	skipped int
}

// Source says where the records are. Its cache makes repeated reports cheap.
type Source struct {
	Cases, Claude, Codex string // Folders: cases, logs of Claude Code, home of Codex.
	CodexUsage           func() ([]allocate.Usage, error)
	Clean                func(string) string // Hides secrets in free text.
	Now                  func() time.Time

	mu    sync.Mutex
	files map[string]parsed
}

// Quota is the last record of one usage window. Known is false when no valid
// record exists.
type Quota struct {
	Agent, Window string
	Percent       int
	Read, Reset   time.Time
	Known         bool
}

type Report struct {
	Now     time.Time
	View    View
	Quotas  []Quota
	Tokens  Tokens
	Titles  map[string]string // By case.
	Stages  map[string]string // By case.
	Phases  []Phase           // From all case records, so it includes past completions.
	Missing []string          // Records that could not be read.
}

type order struct{ Item, Case, State, Next string }
type logged struct {
	Start, End, Item, Summary string
}

func readJSON(path string, into any) error {
	var err error
	for range 3 { // The file may be replaced at this moment.
		var raw []byte
		if raw, err = os.ReadFile(path); err == nil {
			if err = json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), into); err == nil {
				return nil
			}
		} else if errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func clock(s string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

// runFolder finds the order list. The newest one counts if there are several.
func (s *Source) runFolder() (folder, parent string) {
	names, _ := filepath.Glob(filepath.Join(s.Cases, "case-*", "outputs", "run", "queue.json"))
	var newest time.Time
	for _, name := range names {
		if info, err := os.Stat(name); err == nil && info.ModTime().After(newest) {
			newest, folder = info.ModTime(), filepath.Dir(name)
		}
	}
	if folder != "" {
		parent = filepath.Base(filepath.Dir(filepath.Dir(folder)))
	}
	return
}

var numbered = regexp.MustCompile(`P[0-9]{1,4}-[0-9]{1,6}`)

// label drops the priority mark and the number in front of a title.
func label(title string) string {
	if at := numbered.FindStringIndex(title); at != nil && at[0] <= 6 {
		return strings.TrimSpace(title[at[1]:])
	}
	return title
}

// phases leaves out cancelled cases and those moved from their phase to Phase 5.
func phases(rows []catalog.BoardRow) []Phase {
	in := Input{Now: time.Unix(1, 0)}
	seen := map[string]bool{}
	child := func(r catalog.BoardRow) bool { return strings.HasPrefix(r.Parent, "case-") }
	under := map[string]bool{}
	for _, r := range rows {
		if child(r) {
			under[numbered.FindString(r.Title)] = true
		}
	}
	for _, r := range rows {
		item := numbered.FindString(r.Title)
		if item == "" || seen[item] || under[item] && !child(r) {
			continue
		}
		seen[item] = true
		if r.Label == "中止" || r.Label == "再評価待ち" && phaseName(item) != "Phase 5" {
			continue
		}
		state := "ready"
		if r.Label == "完了" || r.Label == "開発完了" {
			state = "done"
		}
		in.Rows = append(in.Rows, Row{Item: item, Case: r.Key, State: state})
	}
	v, _ := Build(in) // The rows are unique and their states are fixed.
	return v.Phases
}

var stateLine = regexp.MustCompile(`(?m)^状態[:：]([^\r\n]*)`)

// stage is the state written in the case record. The label of an owned case
// only says that somebody holds the edit right.
func (s *Source) stage(id, label string) string {
	if label != "作業中" {
		return label
	}
	raw, err := os.ReadFile(filepath.Join(s.Cases, id, "STATUS.md"))
	if err != nil {
		return label
	}
	head, _, _ := strings.Cut(string(raw), "\n## ")
	if m := stateLine.FindStringSubmatch(head); m != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(m[1]), "。")
		if first != "" {
			return short(s.Clean(first), 30)
		}
	}
	return label
}

var sessionPrefix = regexp.MustCompile(`^[0-9a-f]{8}$`)

// contact is the last call of the session that holds the right. An agent name
// carries the first eight digits of its session. A relay holds the right of a
// case whose repository no other session uses. Otherwise it is unknown.
func contact(agent, id, parent string, sessions []SessionSum) (last time.Time) {
	words := strings.Fields(agent)
	relay := slices.Contains(words, "relay") && id != parent
	for _, t := range sessions {
		named := slices.ContainsFunc(words, func(w string) bool { return sessionPrefix.MatchString(w) && strings.HasPrefix(t.Session, w) })
		if (named || relay && t.Case == id) && t.End.After(last) {
			last = t.End
		}
	}
	return
}

func (s *Source) claims(rows []catalog.BoardRow, parent string, sessions []SessionSum) (out []Claim, missing bool) {
	for _, r := range rows {
		if !strings.HasPrefix(r.Key, "case-") || !exists(filepath.Join(s.Cases, r.Key, ".editing", "owner.json")) {
			continue
		}
		store, err := casestore.Open(s.Cases, r.Key)
		if err != nil {
			missing = true
			continue
		}
		state, err := editing.New(store).Observe()
		store.Close()
		if err != nil {
			missing = true
			continue
		}
		if state.Owner == nil {
			continue
		}
		c := Claim{Case: r.Key, Title: label(s.Clean(r.Title)), Agent: s.Clean(*state.Owner), Last: contact(*state.Owner, r.Key, parent, sessions)}
		if state.Since != nil {
			c.Since = clock(*state.Since)
		}
		if c.Last.Before(c.Since) {
			c.Last = time.Time{} // From before this right was taken.
		}
		out = append(out, c)
	}
	return
}

// Read makes the report. A record that cannot be read is named in Missing.
func (s *Source) Read() (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	r := Report{Now: now, Titles: map[string]string{}, Stages: map[string]string{}}
	miss := func(name string) {
		if !slices.Contains(r.Missing, name) {
			r.Missing = append(r.Missing, name)
		}
	}
	board, warnings, err := (catalog.Catalog{Cases: s.Cases}).Board()
	if err != nil {
		return Report{}, err
	}
	if len(warnings) > 0 {
		miss("一部の案件")
	}
	for _, b := range board {
		title := s.Clean(b.Title)
		if item := numbered.FindString(b.Title); item != "" {
			title = item + " " + label(title)
		}
		r.Titles[b.Key], r.Stages[b.Key] = title, s.stage(b.Key, b.Label)
	}
	r.Phases = phases(board)

	in := Input{Now: now, Recent: recentShown}
	auto := filepath.Join(filepath.Dir(s.Cases), "autopilot")
	in.Stopped = exists(filepath.Join(auto, "STOP"))
	folder, parent := s.runFolder()
	queue, log, names := readTurns(folder, &in, miss)
	labels := map[string]string{}
	for _, b := range board {
		labels[b.Key] = b.Label
	}
	held := func(id string) bool {
		return exists(filepath.Join(auto, "holds", id+".json")) || exists(filepath.Join(s.Cases, id, "relay", "STOP")) || labels[id] == "停止中" || labels[id] == "停止要求中"
	}
	// A stop on the parent case stops every case of the order list.
	in.Stopped = in.Stopped || parent != "" && held(parent)
	itemCase := map[string]string{}
	listed := map[string]bool{}
	for _, b := range board {
		if item := numbered.FindString(b.Title); item != "" {
			itemCase[item] = b.Key
		}
	}
	for _, q := range queue {
		itemCase[q.Item] = q.Case
		listed[q.Case] = true
		in.Rows = append(in.Rows, Row{Item: q.Item, Case: q.Case, State: q.State, Next: s.Clean(q.Next), Title: label(r.Titles[q.Case]), Held: held(q.Case)})
	}
	for _, b := range board {
		if strings.HasPrefix(b.Key, "case-") && !listed[b.Key] && b.Key != parent && b.Label != "完了" && b.Label != "開発完了" && held(b.Key) {
			in.Rows = append(in.Rows, Row{Item: b.Key, Case: b.Key, State: "ready", Title: r.Titles[b.Key], Held: true})
		}
	}
	for _, l := range log {
		_, end := l.span()
		in.Done = append(in.Done, Done{Item: l.Item, Summary: s.Clean(l.Summary), End: end})
	}

	files, bad := s.logs(now)
	if bad {
		miss("一部の会話の記録")
	}
	for _, f := range files {
		if f.skipped > 1 { // The last line may still be being written.
			miss("会話の記録の一部の行")
		}
	}
	runs := match(files, log, in.Turns, itemCase, parent, now)
	calls := joined(files)
	if r.Tokens, err = window(calls, runs, firstDay(now)); err != nil {
		miss("トークンの集計")
	}
	var unread bool
	if in.Claims, unread = s.claims(board, parent, r.Tokens.Sessions); unread {
		miss("作業開始の記録の一部")
	}
	// A session with a turn may also hold the right of the parent case.
	in.Claims = slices.DeleteFunc(in.Claims, func(c Claim) bool {
		return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(strings.Fields(c.Agent), name) })
	})
	if r.View, err = Build(in); err != nil {
		miss("作業予定の内容")
		// Still show the work in progress and every hold, by case.
		in.Rows = heldRows(in, r.Titles)
		if r.View, err = Build(in); err != nil {
			return Report{}, err
		}
	}
	r.Quotas = s.quotas(folder, now)
	return r, nil
}

// joined counts a Codex session once, also when it is spread over files.
func joined(files []parsed) (calls []Call) {
	var points []point
	for _, f := range files {
		if f.points == nil {
			calls = append(calls, f.calls...)
		}
		points = append(points, f.points...)
	}
	codex, _ := codexCalls(points)
	return append(calls, codex...)
}

// window keeps the days from first on. A session that began earlier keeps its
// real start and first call, and is not counted as begun in the window.
func window(calls []Call, runs []Run, first time.Time) (Tokens, error) {
	all, err := Summarize(calls, runs, time.Local)
	if err != nil {
		return Tokens{}, err
	}
	// Remove copies before cutting, or a copy could count without its original.
	inside, err := Summarize(slices.DeleteFunc(unique(calls), func(c Call) bool { return c.At.Before(first) }), runs, time.Local)
	if err != nil {
		return Tokens{}, err
	}
	day := first.Format("2006-01-02")
	all.Days = slices.DeleteFunc(all.Days, func(d DaySum) bool { return d.Day < day })
	all.Sessions = slices.DeleteFunc(all.Sessions, func(s SessionSum) bool { return s.End.Before(first) })
	all.Cases = inside.Cases
	return all, nil
}

func unique(calls []Call) (out []Call) {
	index := map[[2]string]int{}
	for _, c := range calls {
		key := [2]string{c.Agent, c.ID}
		if i, ok := index[key]; ok {
			out[i] = merge(out[i], c)
		} else {
			index[key] = len(out)
			out = append(out, c)
		}
	}
	return
}

func firstDay(now time.Time) time.Time {
	y, m, d := now.In(time.Local).Date()
	return time.Date(y, m, d-tokenDays+1, 0, 0, 0, 0, time.Local)
}

func readLog(path string) (out []logged, bad bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, !errors.Is(err, fs.ErrNotExist)
	}
	for line := range strings.Lines(string(raw)) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var l logged
		if json.Unmarshal([]byte(line), &l) != nil || clock(l.Start).IsZero() {
			bad = true
			continue
		}
		out = append(out, l)
	}
	return
}

// span adds the date to the end, which is only a time of day in the log.
func (l logged) span() (start, end time.Time) {
	start = clock(l.Start)
	t, err := time.Parse("15:04", l.End)
	if err != nil {
		return start, start
	}
	y, m, d := start.Date()
	end = time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, time.Local)
	if end.Before(start) {
		end = end.AddDate(0, 0, 1)
	}
	return
}

func (s *Source) quotas(folder string, now time.Time) []Quota {
	claude := Quota{Agent: "Claude"}
	var u struct{ Percent, Reset float64 }
	name := filepath.Join(folder, "usage.json")
	if info, err := os.Stat(name); folder != "" && err == nil && readJSON(name, &u) == nil {
		reset := time.Unix(int64(u.Reset), 0)
		if reset.After(now) && u.Percent >= 0 {
			claude = Quota{"Claude", "使用率の高い方の枠", int(u.Percent), info.ModTime(), reset, true}
		}
	}
	out := []Quota{claude}
	found := false
	if rows, err := s.CodexUsage(); err == nil {
		for _, w := range rows {
			if w.ResetsAt.After(now) {
				out = append(out, Quota{"Codex", w.Window, w.UsedPercent, w.ReadAt, w.ResetsAt, true})
				found = true
			}
		}
	}
	if !found {
		out = append(out, Quota{Agent: "Codex"})
	}
	return append(out, Quota{Agent: "Antigravity"}) // It keeps no record of its limits.
}

// logs reads the session logs changed in the window, each version only once.
func (s *Source) logs(now time.Time) (out []parsed, bad bool) {
	type job struct {
		path  string
		codex bool
		info  fs.FileInfo
	}
	var jobs []job
	first := firstDay(now)
	walk := func(root string, codex bool) {
		if root == "" || !exists(root) {
			return
		}
		if filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				bad = true
				return nil
			}
			if d.Type().IsRegular() && strings.HasSuffix(path, ".jsonl") {
				// The folder entry is updated late while a tool keeps the log open.
				if info, err := os.Stat(path); err == nil && !info.ModTime().Before(first) {
					jobs = append(jobs, job{path, codex, info})
				}
			}
			return nil
		}) != nil {
			bad = true
		}
	}
	walk(s.Claude, false)
	if s.Codex != "" {
		walk(filepath.Join(s.Codex, "sessions"), true)
		walk(filepath.Join(s.Codex, "archived_sessions"), true)
	}
	results := make([]parsed, len(jobs))
	failed := make([]bool, len(jobs))
	var wait sync.WaitGroup
	slots := make(chan struct{}, max(1, runtime.NumCPU()/2))
	for i, j := range jobs {
		if old, ok := s.files[j.path]; ok && old.size == j.info.Size() && old.changed.Equal(j.info.ModTime()) {
			results[i] = old
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			p, err := parse(j.path, j.codex)
			p.size, p.changed = j.info.Size(), j.info.ModTime()
			results[i], failed[i] = p, err != nil
		}()
	}
	wait.Wait()
	s.files = map[string]parsed{}
	for i, j := range jobs {
		if failed[i] {
			bad = true
			continue
		}
		s.files[j.path] = results[i]
		out = append(out, results[i])
	}
	return
}

func parse(path string, codex bool) (parsed, error) {
	f, err := os.Open(path)
	if err != nil {
		return parsed{}, err
	}
	defer f.Close()
	p := parsed{cwd: workFolder(f)}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return p, err
	}
	if !codex {
		p.calls, p.skipped, err = ReadClaude(f)
		return p, err
	}
	p.points, p.skipped, err = readPoints(f)
	calls, bad := codexCalls(p.points)
	p.calls, p.skipped = calls, p.skipped+bad
	return p, err
}

// workFolder takes only the folder of the session from its first lines.
func workFolder(r io.Reader) string {
	br := bufio.NewReader(io.LimitReader(r, 4<<20))
	for range 40 {
		line, err := br.ReadBytes('\n')
		var o struct {
			Cwd     string
			Payload struct{ Cwd string }
		}
		if json.Unmarshal(line, &o) == nil {
			if o.Cwd != "" {
				return o.Cwd
			}
			if o.Payload.Cwd != "" {
				return o.Payload.Cwd
			}
		}
		if err != nil {
			break
		}
	}
	return ""
}

// boundCase reads which case the repository around a folder belongs to.
func boundCase(folder string) string {
	for range 6 {
		if !filepath.IsAbs(folder) || strings.HasPrefix(folder, `\\`) {
			return ""
		}
		var b struct{ Case string }
		raw, err := os.ReadFile(filepath.Join(folder, ".ai-org.json"))
		if err == nil {
			json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &b)
			return b.Case
		}
		up := filepath.Dir(folder)
		if up == folder {
			break
		}
		folder = up
	}
	return ""
}

// match links sessions to cases: by the repository of the session, and for the
// repository of the parent case by the time of the logged turns. The latter is
// an estimate, because the log does not name the session.
func match(files []parsed, log []logged, turns []Turn, itemCase map[string]string, parent string, now time.Time) []Run {
	found := groupSessions(files)
	type work struct {
		start time.Time
		id    string
	}
	var works []work
	for _, l := range log {
		start, _ := l.span()
		works = append(works, work{start, itemCase[l.Item]})
	}
	for _, t := range turns {
		works = append(works, work{t.Start, t.Case})
	}
	var oldest time.Time
	for _, w := range works {
		if oldest.IsZero() || w.start.Before(oldest) {
			oldest = w.start
		}
	}
	// The nearest session before the turn, if it is the only candidate.
	owner := map[string][]string{}
	for _, w := range works {
		var near []string
		for id, s := range found {
			if s.claude && parent != "" && s.home == parent && !s.start.Before(w.start.Add(-matchBefore)) && s.start.Before(w.start.Add(time.Minute)) && !s.end.Before(w.start) {
				near = append(near, id)
			}
		}
		if len(near) == 1 {
			owner[near[0]] = append(owner[near[0]], w.id)
		}
	}
	yes, no := true, false
	var runs []Run
	for id, s := range found {
		r := Run{Session: id, Case: s.home}
		if ids := owner[id]; len(ids) > 0 {
			r.Useful = &yes
			if len(slices.Compact(ids)) == 1 {
				r.Case = ids[0]
			}
		} else if s.claude && parent != "" && s.home == parent && !oldest.IsZero() && s.start.After(oldest) && len(s.calls) < unusedCalls && now.Sub(s.end) >= unusedSilent {
			r.Useful = &no
		}
		runs = append(runs, r)
	}
	return runs
}

func readTurns(folder string, in *Input, miss func(string)) ([]order, []logged, []string) {
	var queue []order
	var log []logged
	var names []string // Sessions with a turn.
	if folder == "" {
		miss("作業予定")
	} else {
		if readJSON(filepath.Join(folder, "queue.json"), &queue) != nil {
			miss("作業予定")
		}
		var turns []struct {
			At                         float64
			Start, Item, Case, Session string
		}
		if err := readJSON(filepath.Join(folder, "turn.json"), &turns); err != nil && !errors.Is(err, fs.ErrNotExist) {
			miss("実行中の記録")
		}
		for _, t := range turns {
			if t.Session != "" {
				names = append(names, t.Session)
			}
			in.Turns = append(in.Turns, Turn{Item: t.Item, Case: t.Case, Agent: "Claude Code", Start: clock(t.Start), Last: time.UnixMilli(int64(t.At * 1000))})
		}
		var bad bool
		if log, bad = readLog(filepath.Join(folder, "runlog.jsonl")); bad {
			miss("実行ログ")
		}
	}
	return queue, log, names
}

type matchedSession struct {
	id, home   string
	start, end time.Time
	calls      map[string]bool
	claude     bool
}

func groupSessions(files []parsed) map[string]*matchedSession {
	found := map[string]*matchedSession{}
	bound := map[string]string{}
	for _, f := range files {
		home, ok := bound[f.cwd]
		if !ok {
			home = boundCase(f.cwd)
			bound[f.cwd] = home
		}
		for _, c := range f.calls {
			s := found[c.Session]
			if s == nil {
				s = &matchedSession{id: c.Session, home: home, start: c.At, end: c.At, calls: map[string]bool{}, claude: c.Agent == "claude"}
				found[c.Session] = s
			}
			if s.home == "" {
				s.home = home
			}
			if c.At.Before(s.start) {
				s.start = c.At
			}
			if c.At.After(s.end) {
				s.end = c.At
			}
			s.calls[c.ID] = true
		}
	}
	return found
}

func heldRows(in Input, titles map[string]string) []Row {
	var holds []Row
	for _, row := range in.Rows {
		if row.Held && row.Case != "" && !slices.ContainsFunc(holds, func(h Row) bool { return h.Case == row.Case }) {
			holds = append(holds, Row{Item: row.Case, Case: row.Case, State: "ready", Title: titles[row.Case], Held: true})
		}
	}
	return holds
}
