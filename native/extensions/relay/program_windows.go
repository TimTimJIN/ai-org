package relay

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxHops = 20 // Messages in one round, whatever the rules decide.

const NextTask = "案件の STATUS.md の「次の作業」から、いちばん優先度の高い1件を選んで進めてください。選んだ作業を返答の冒頭に書いてください。"

var agentNames = map[string]string{claudeSide: "Claude Code", codexSide: "Codex"}

// Program relays between Claude Code and Codex: one implements, the other
// reviews, and an approval swaps the two. There is no chat to plan with or to
// ask, so such proposals are declined. It is used once.
type Program struct {
	Cases, Case, Project string
	Sides                map[string]*CLI
	Rounds, MaxReviews   int
	MaxInputChars        int
	Limit, Turn          time.Duration
	// Tool is how the named agent calls ai-org, Finish how it returns the claim,
	// up to the token file.
	Tool, Finish func(agent string) string
	Head         func() string // The commit the reviewer compares with.
	// Base and Report, when set, begin with the review of what was committed
	// after Base. Report is what its implementer says. Run then takes no task.
	Base, Report string
	// Changed fails unless files differ between Base and HEAD. It is asked before
	// every review, since a fix can undo everything.
	Changed   func() error
	KeepRoles bool // An approval does not swap the two.
	// Codex, when set, holds the claim for Codex and commits its changes. Its
	// sandbox cannot write to .git, and runs as a user whose token file the
	// relay cannot read. Without it Codex does both, like Claude Code.
	Codex   *Custody
	Out     io.Writer
	Started func(run, dir string) // Called once, before anything is sent.

	poll       time.Duration
	run        string
	started    time.Time
	store      *casestore.Store
	claims     *editing.Manager
	dir        *os.Root // The relay folder of the case.
	folder     string
	count, sum int
	logged     error
}

// Custody is what the relay does on behalf of a sandboxed agent. The token
// stays with the relay. Commit asks stop once more before it commits.
type Custody struct {
	Claim   func(agent, token string) error
	Commit  func(ctx context.Context, run, token string, stop func() error) error
	Release func(token string) error
}

// stopped is a stop with its own words that Classify knows by kind.
type stopped struct {
	text string
	kind error
}

func (s stopped) Error() string { return s.text }
func (s stopped) Unwrap() error { return s.kind }

// Run relays the task. The error says why it stopped.
func (p *Program) Run(ctx context.Context, task string) (err error) {
	if p.run != "" || p.Sides[claudeSide] == nil || p.Sides[codexSide] == nil || p.Tool == nil || p.Finish == nil || p.Head == nil || p.Out == nil ||
		p.Rounds < 1 || p.Rounds > 20 || p.MaxReviews < 1 || p.MaxReviews > 10 || p.MaxInputChars < 1 || p.Limit <= 0 || p.Turn <= 0 || !utf8.ValidString(task) {
		return errors.New("中継の設定が不正です。")
	}
	if (p.Base == "") != (strings.TrimSpace(p.Report) == "") || !utf8.ValidString(p.Base+p.Report) || p.Base != "" && (p.Rounds != 1 || task != "" || p.Changed == nil) {
		return errors.New("レビューから始める中継の設定が不正です。")
	}
	if p.Base != "" {
		task = "実装済みの変更（" + p.Base + " から後）を、レビューから始めて仕上げる。"
	}
	if task = strings.TrimSpace(task); task == "" {
		return errors.New("依頼が空です。")
	}
	if p.poll == 0 {
		p.poll = time.Second
	}
	p.started = time.Now()
	if p.store, err = casestore.Open(p.Cases, p.Case); err != nil {
		return err
	}
	defer p.store.Close()
	p.claims = editing.New(p.store)
	folder, err := os.OpenRoot(filepath.Join(p.Cases, p.Case))
	if err != nil {
		return err
	}
	defer folder.Close()
	if err = folder.MkdirAll("relay", 0700); err != nil {
		return err
	}
	if p.dir, err = folder.OpenRoot("relay"); err != nil {
		return err
	}
	defer p.dir.Close()
	for name, text := range map[string]string{
		"PENDING": "前の中継の送信結果が未確認です。相手の実行状況を確認してください。",
		"STOP":    "停止ファイルがあります。再開してよければ、利用者が中継の停止を解除してください。",
	} {
		if _, err = p.dir.Lstat(name); err == nil {
			return stopped{text, ErrUserStop}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	run := time.Now().Format("20060102-150405") + "-" + randomHex(2)
	mark, _ := json.Marshal(map[string]any{"run": run, "pid": os.Getpid(), "at": isoNow()})
	if err = p.store.Create("relay/RUNNING", mark); errors.Is(err, os.ErrExist) {
		return errors.New("この案件では別の中継が動いています（relay\\RUNNING）。止まっていることを確かめてから消してください。")
	} else if err != nil {
		return err
	}
	defer func() {
		// Never remove the mark of someone else.
		if now, e := p.store.Read("relay/RUNNING"); e == nil && string(now) == string(mark) {
			err = errors.Join(err, p.store.Remove("relay/RUNNING"))
		}
	}()
	p.run, p.folder = run, filepath.Join(p.Cases, p.Case, "relay", run)
	if err = p.dir.Mkdir(run, 0700); err != nil {
		return err
	}
	if p.Started != nil {
		p.Started(run, p.folder)
	}
	defer func() {
		if err != nil {
			p.log("stop", map[string]any{"reason": err.Error()})
		}
	}()
	p.log("start", map[string]any{"text": fmt.Sprintf("依頼：%s\n回数：%d\nつなぎ方：%s、%s", task, p.Rounds, p.Sides[claudeSide].describe(), p.Sides[codexSide].describe())})
	previous := ""
	for n := 1; n <= p.Rounds; n++ {
		if n > 1 {
			task = NextTask
		}
		plan, err := p.round(ctx, n, task, previous)
		if err != nil {
			return err
		}
		previous = fmt.Sprintf("ラウンド %d：%s が実装し、%s がレビューで承認した", n, plan.Implementer, plan.Reviewer)
		p.log("done", map[string]any{"text": previous + "。"})
	}
	return p.logged
}

func (c *CLI) describe() string {
	if c.Unattended {
		return agentNames[c.Side] + "（CLI・無人モード）"
	}
	return agentNames[c.Side] + "（CLI）"
}

func (p *Program) round(ctx context.Context, n int, task, previous string) (plan editing.Plan, err error) {
	held := false
	release := func() error {
		if !held {
			return nil
		}
		held = false
		return p.Codex.Release(p.token(agentNames[codexSide]))
	}
	defer func() { err = errors.Join(err, release()) }()
	if plan, err = p.claims.Plan(); err != nil {
		return plan, err
	}
	if plan.Warning != "" {
		return plan, errors.New(plan.Warning)
	}
	r := round{Options: Options{MaxReviews: p.MaxReviews}, keep: p.KeepRoles}
	for side, name := range agentNames {
		if name == plan.Implementer {
			r.Implementer = side
		}
	}
	base := p.Base
	if base == "" {
		base = p.Head()
	}
	p.log("round", map[string]any{"round": n, "implementer": plan.Implementer, "reviewer": plan.Reviewer, "base": base})
	target, why := r.first(), "チャットの AI が用意されていないので、計画を省いて実装から始める。"
	report, review, note, renewed := p.Report, "", "", true
	if p.Base != "" && target == r.impl {
		target, why = r.rev, "実装済みの変更を渡されたので、担当予定のレビュー担当 "+plan.Reviewer+" から始める。"
	}
	for hops := 0; ; hops++ {
		p.route(target, why)
		switch target.Step {
		case "stop":
			return plan, errors.New(why)
		case "done":
			if p.KeepRoles {
				if err = p.unclaimed("承認されましたが、編集権を %s が持ったままです。"); err != nil {
					return plan, err
				}
				p.log("turn", map[string]any{"text": "入れ替えない指定なので、担当予定はそのまま。"})
				return plan, nil
			}
			swap, err := p.claims.CompleteTurn(p.agent(plan.Implementer), plan.Revision)
			if err != nil {
				return plan, err
			}
			if swap == "" {
				swap = "交互ではないため、担当予定はそのまま。"
			}
			p.log("turn", map[string]any{"text": swap})
			return plan, nil
		}
		if hops == maxHops {
			return plan, fmt.Errorf("1ラウンドの送信が上限（%d 通）に達しました。人の判断を待ちます。", maxHops)
		}
		if p.Base != "" {
			if err = p.ready(target, renewed); err != nil {
				return plan, err
			}
			if renewed {
				p.Sides[target.Endpoint].session = ""
			}
			note = p.context(target.Step, review, note, renewed)
		}
		prompt := ""
		switch {
		case target.Step == "review":
			prompt = p.reviewPrompt(plan, n, report, base, note)
		case review != "":
			prompt = p.fixPrompt(plan, n, review, note)
		default:
			prompt = p.implementPrompt(plan, n, task, previous, note)
		}
		note = ""
		if target.Step == "implement" && p.keeps(plan.Implementer) && !held {
			if err = p.stop(false); err != nil {
				return plan, err
			}
			if err = p.Codex.Claim(p.agent(plan.Implementer), p.token(plan.Implementer)); err != nil {
				return plan, fmt.Errorf("Codex のための編集権を取得できませんでした：%w", err)
			}
			held = true
		}
		reply, marker, err := p.ask(ctx, target, prompt)
		if err != nil {
			return plan, err
		}
		if p.Base != "" {
			p.tell(target, marker, reply)
		}
		if target.Step == "review" {
			review = reply
		} else {
			// Only the first request of a round tells about the one before.
			report, previous = reply, ""
			if marker == "READY_FOR_REVIEW" && held {
				if err = p.stop(false); err == nil {
					err = p.Codex.Commit(ctx, p.run, p.token(plan.Implementer), func() error { return p.stop(false) })
				}
				if err != nil {
					return plan, fmt.Errorf("Codex の変更をコミットできませんでした：%w", err)
				}
				if err = release(); err != nil {
					return plan, err
				}
			}
		}
		// Nothing empty is passed on: a fixer without findings would get an ordinary task.
		if p.Base != "" && (marker == "CHANGES_REQUESTED" || marker == "READY_FOR_REVIEW") && !hasBody(reply) {
			return plan, errors.New(agentNames[target.Endpoint] + " の返答に" + map[string]string{"review": "指摘", "implement": "報告"}[target.Step] +
				"の本文がないので、次の依頼を送らずに止めました。記録を確認してください。")
		}
		next := r.next(target, marker)
		why = r.why(target, marker, next)
		renewed = next != target // A declined question goes on in its conversation.
		if !renewed {
			note = "相談の提案は、中継の規則で断られました（" + why + "）。自分の判断で進めてください。"
		}
		target = next
	}
}

// why explains what next decided.
func (r *round) why(from Target, marker string, to Target) string {
	who, impl, rev := agentNames[from.Endpoint], agentNames[r.impl.Endpoint], agentNames[r.rev.Endpoint]
	switch {
	case marker == "BLOCKED":
		return who + "が「進められない」（RELAY: BLOCKED）と返した。人の判断を待つ。"
	case to == from:
		return "相談先のチャットの AI が用意されていないので断り、自分の判断で進めてもらう。"
	case marker == "REPLAN":
		return who + "が計画のやり直しを提案したが、チャットの AI が用意されていないので、人の判断を待つ。"
	case to == r.rev:
		return "実装が終わったので、担当予定のレビュー担当 " + rev + " が確かめる。"
	case to == r.impl:
		return rev + "が直してほしい点を挙げたので、" + impl + "に戻す。"
	case to.Step == "done":
		if r.keep {
			return rev + "が承認した。担当は入れ替えずにラウンドを終える。"
		}
		return rev + "が承認した。担当を入れ替えてラウンドを終える。"
	case marker == "CHANGES_REQUESTED" && from == r.rev:
		return fmt.Sprintf("レビューの往復が上限（%d 回）に達した。人の判断を待つ。", r.MaxReviews)
	case from == r.rev:
		return "レビューの返答の印が想定外（" + marker + "）。"
	}
	return "実装の返答の印が想定外（" + marker + "）。"
}

func (p *Program) route(t Target, why string) {
	step := map[string]string{"implement": "実装", "review": "コードレビュー", "done": "承認・ラウンド終了", "stop": "停止"}[t.Step]
	who, where := agentNames[t.Endpoint], ""
	if who != "" {
		where = who + "で"
	}
	text := "次は" + where + "「" + step + "」：" + why
	p.log("route", map[string]any{"step": t.Step, "to": who, "text": text})
	if p.Base == "" {
		fmt.Fprintln(p.Out, "[ai-org relay] "+text)
	}
}

// ready makes sure that the next request of a relay that begins with the review
// leaves no claim behind, and that a review has something to look at.
func (p *Program) ready(t Target, renewed bool) error {
	if err := p.stop(false); err != nil {
		return err
	}
	if !renewed && p.Sides[t.Endpoint].session == "" {
		return errors.New(agentNames[t.Endpoint] + " の返答に会話IDがなく、同じ会話を続けられないので、次の依頼を送らずに止めました。" +
			"その会話が編集権を持ったままかもしれません。確認してください。")
	}
	if !renewed && t.Step == "implement" {
		return nil // Its question was declined, so it may still hold the claim.
	}
	if err := p.unclaimed("%s が編集権を持ったままなので、次の依頼を送らずに止めました。編集権を返してから、レビューから始め直してください。"); err != nil || t.Step != "review" {
		return err
	}
	return p.Changed()
}

// unclaimed fails, naming the holder, while anybody holds the claim.
func (p *Program) unclaimed(format string) error {
	status, err := p.claims.Observe()
	if err == nil && status.Owner != nil {
		err = fmt.Errorf(format, *status.Owner)
	}
	return err
}

// The lines the relay asks for: the number of findings, the mark and the
// relay-id. Each is compared with a whole line from plain. relay.py has the
// same rules.
const listItem = `(?:[0-9①-⑳]{1,3} ?)?` // Its number in a list.

var (
	findingsLine = regexp.MustCompile("^" + listItem + `指摘の件数 ?: ?([0-9]{1,6}) ?件?$`)
	askedLine    = regexp.MustCompile("^" + listItem + `(?:指摘の件数 ?: ?[0-9]{1,6} ?件?|RELAY ?: ?[A-Z]+(?: (?i:relay-id) ?:)?(?: [0-9A-Za-z-]+)?|(?i:relay-id) ?:(?: ?[0-9A-Za-z-]+)?) ?`)
	markLine     = regexp.MustCompile("^" + listItem + `RELAY ?: ?[A-Z]{3,}`)
	fenceLine    = regexp.MustCompile("^[ \\t>]*(?:`{3,}|~{3,})[ \\t]*[0-9A-Za-z_+-]*[ \\t]*$")
)

func alnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// plain drops the decoration of one line (bold, quotes, bullets, brackets) and
// makes full-width letters, digits, signs and blanks ordinary ones.
func plain(line string) string {
	line = strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' {
			r -= 0xFEE0
		}
		switch {
		case r == '_' || r == '\\' || unicode.In(r, unicode.Cf, unicode.Mn, unicode.Me): // Unseen ones too.
			return -1
		case r >= '\u2010' && r <= '\u2015' || r == '\u2212':
			return '-'
		case alnum(r) || r == ':' || r == '-':
			return r
		}
		return ' '
	}, line)
	var words []string
	for _, word := range strings.Fields(line) { // Without rules and bullets, but with the hyphens of a relay-id.
		if word = strings.Trim(word, "-"); word != "" {
			words = append(words, word)
		}
	}
	return strings.Join(words, " ")
}

func replyLines(reply string) []string {
	return strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(reply), "\n")
}

// findings is how many the reviewer counted, or nil when it does not say.
func findings(reply string) any {
	var found any
	for _, line := range replyLines(reply) {
		if m := findingsLine.FindStringSubmatch(plain(line)); m != nil {
			found, _ = strconv.Atoi(m[1])
		}
	}
	return found
}

// onlyAsked reports whether a line from plain has nothing but such items.
func onlyAsked(words string) bool {
	for words != "" {
		at := askedLine.FindStringIndex(words)
		if at == nil {
			return false
		}
		words = words[at[1]:]
	}
	return true
}

// hasBody reports whether a reply says anything beside the lines the relay
// itself asks for: the mark, the number of findings and the relay-id. Such a
// line with more after it is part of the body.
func hasBody(reply string) bool {
	return slices.ContainsFunc(replyLines(reply), func(line string) bool {
		words := plain(line)
		return strings.ContainsFunc(words, alnum) && !fenceLine.MatchString(line) && !onlyAsked(words)
	})
}

// tell shows the mark and the number of findings. The rest is in the record.
func (p *Program) tell(t Target, marker, reply string) {
	name, count := "修正", ""
	if t.Step == "review" {
		name = "レビュー"
		n := findings(reply)
		p.log("review", map[string]any{"marker": marker, "findings": n})
		if marker == "APPROVED" || marker == "CHANGES_REQUESTED" {
			if count = "　指摘の件数：不明"; n != nil {
				count = fmt.Sprintf("　指摘の件数：%d", n)
			}
		}
	}
	fmt.Fprintf(p.Out, "[ai-org relay] %s（%s）：%s%s\n", name, agentNames[t.Endpoint], marker, count)
}

// stop reports whether a person or the time limit ends the relay.
func (p *Program) stop(waiting bool) error {
	status, err := p.claims.Observe()
	if err != nil {
		return err
	}
	if status.State != "active" {
		text := "案件画面で一時停止が要求されました。"
		if waiting {
			text += "相手の返答を待つのをやめました。"
		}
		return stopped{text, ErrUserStop}
	}
	if _, err = p.dir.Lstat("STOP"); err == nil {
		return stopped{"停止ファイル（relay stop）が置かれました。", ErrUserStop}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if time.Since(p.started) > p.Limit {
		return stopped{fmt.Sprintf("時間の上限（%d 分）に達しました。", int(p.Limit/time.Minute)), ErrTimeLimit}
	}
	return nil
}

// ask sends one message and returns the reply without its closing mark.
func (p *Program) ask(ctx context.Context, t Target, prompt string) (string, string, error) {
	if ctx.Err() != nil {
		return "", "", ErrUserStop
	}
	if err := p.stop(false); err != nil {
		return "", "", err
	}
	p.count++
	// Random, so that no text passed on can hold the mark of a later request.
	id := fmt.Sprintf("%s-%d-%s", p.run, p.count, randomHex(3))
	short := " 重複する背景説明は省き、結果・根拠・未解決点を原則500字以内で。必要な指摘は省略しない。"
	if t.Step == "review" { // A short review costs more: what it leaves out comes back as another round.
		short = " 重複する背景説明は省く。指摘に字数と件数の上限はない。"
	}
	text := "relay-id: " + id + "\n" + strings.TrimRight(prompt, " \t\r\n") +
		"\n\n（返答の最後の行は、印のあとに空白と relay-id を付けて `RELAY: <印> " + id + "` の形にしてください。）" +
		short +
		"\n\nrelay-id: " + id
	name, role := agentNames[t.Endpoint], map[string]string{"implement": "implementer", "review": "reviewer"}[t.Step]
	n := utf8.RuneCountInString(text)
	if n > p.MaxInputChars-p.sum {
		p.log("input_limit", map[string]any{"to": name, "used": p.sum, "requested": n, "limit": p.MaxInputChars})
		return "", "", errors.New("累積入力文字数の上限に達するため送信前に停止しました。")
	}
	p.sum += n
	p.log("send", map[string]any{"to": name, "role": role, "text": text, "input_chars": n, "total_input_chars": p.sum})
	if p.logged != nil {
		return "", "", p.logged // Nothing is sent without a record.
	}
	cli := p.Sides[t.Endpoint]
	reply, err := p.deliver(ctx, cli, t, text)
	if len(cli.Usage) != 0 {
		p.log("cli_usage", map[string]any{"endpoint": t.Endpoint, "role": role, "usage": cli.Usage})
	}
	if err != nil {
		// The request may have arrived before its reply was lost.
		f, e := p.dir.OpenFile("STOP", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e == nil {
			_, e = f.WriteString("確認待ち relay-id: " + id + "\n")
			e = errors.Join(e, f.Close())
		}
		if errors.Is(e, os.ErrExist) {
			e = nil
		}
		p.log("delivery_unknown", map[string]any{"endpoint": t.Endpoint, "relay_id": id})
		if e != nil {
			err = stopped{err.Error() + "（停止ファイルを書けませんでした：" + e.Error() + "）", nil}
		}
		return "", "", err
	}
	body, marker := closing(reply, id, p.Base != "")
	p.log("reply", map[string]any{"from": name, "role": role, "marker": orNil(marker), "text": reply, "reply_chars": utf8.RuneCountInString(reply)})
	if marker == "" {
		return "", "", errors.New(name + " の返答に終わりの印（RELAY: …）がありません。記録を確認してください。")
	}
	return body, marker, p.logged
}

// deliver waits for the reply and gives up as soon as the relay is to stop.
func (p *Program) deliver(parent context.Context, cli *CLI, t Target, text string) (string, error) {
	ctx, cancel := context.WithCancelCause(parent)
	limited, release := context.WithTimeoutCause(ctx, p.Turn, fmt.Errorf("%s が %d 秒で返答しませんでした。", agentNames[t.Endpoint], int(p.Turn/time.Second)))
	defer release()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(p.poll)
		defer tick.Stop()
		unread := 0
		for {
			select {
			case <-limited.Done():
				return
			case <-tick.C:
				err := p.stop(true)
				if err == nil {
					unread = 0
					continue
				}
				// The agent itself changes the claim meanwhile, so one failed
				// reading is no reason to end its work. A stop always is.
				if unread++; errors.As(err, new(stopped)) || unread == 5 {
					cancel(err)
					return
				}
			}
		}
	}()
	reply, err := cli.Send(limited, t, text)
	if err != nil && limited.Err() != nil {
		err = context.Cause(limited)
		if parent.Err() != nil {
			err = ErrUserStop
		}
	}
	cancel(nil)
	<-done
	return reply, err
}

var closingMark = regexp.MustCompile("(?m)^[ \\t>*`]*RELAY:[ \\t]*([A-Z_]+)(?:[ \\t]+`?([0-9A-Za-z-]+))?")

// markTail is the decoration that may follow a mark.
const markTail = " \t\u3000\u00a0*_`~\\|\"'」』）)]】.。"

var known = []string{"READY_FOR_REVIEW", "BLOCKED", "APPROVED", "CHANGES_REQUESTED", "PLANNED", "ANSWERED", "CONSULT", "REPLAN"}

// ownMark is the mark of a relay that starts with the review: the last line
// that looks like one decides. It is none when it names another request or
// cannot be read whole, and none when anything but decoration follows it.
// Without a relay-id it has to be the final line.
func ownMark(reply, id string) string {
	lines := slices.DeleteFunc(replyLines(reply), func(line string) bool { return strings.TrimSpace(line) == "" })
	for i, line := range slices.Backward(lines) {
		if !markLine.MatchString(plain(line)) {
			continue
		}
		line = strings.TrimSpace(line)
		m := closingMark.FindStringSubmatch(line)
		if m == nil || !slices.Contains(known, m[1]) || m[2] != "" && m[2] != id ||
			m[2] == "" && i != len(lines)-1 || strings.Trim(line[len(m[0]):], markTail) != "" {
			return ""
		}
		return m[1]
	}
	return ""
}

// closing finds the last mark for this request. A final line that names no
// request at all is accepted too. One that names another is an old reply.
// With own, only what ownMark takes counts.
func closing(reply, id string, own bool) (body, marker string) {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(reply, "\r\n", "\n"), " \t\r\n"), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if own {
		if marker = ownMark(reply, id); marker == "" {
			return reply, ""
		}
	} else {
		for _, m := range closingMark.FindAllStringSubmatch(reply, -1) {
			if m[2] == id && slices.Contains(known, m[1]) {
				marker = m[1]
			}
		}
	}
	if marker == "" {
		m := closingMark.FindStringSubmatch(last)
		if m == nil || m[2] != "" || !slices.Contains(known, m[1]) || strings.Trim(last[len(m[0]):], " `*") != "" {
			return reply, ""
		}
		marker = m[1]
	}
	if last == "RELAY: "+marker || last == "RELAY: "+marker+" "+id {
		lines = lines[:len(lines)-1]
		return strings.Join(lines, "\n"), marker
	}
	return reply, marker
}

// log appends to the events and, for what a person follows, to the transcript.
func (p *Program) log(kind string, values map[string]any) {
	at := isoNow()
	entry := map[string]any{"at": at, "kind": kind}
	for k, v := range values {
		entry[k] = v
	}
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(entry)
	if err == nil {
		err = p.append("events.jsonl", b.String())
	}
	if head := map[string]string{"send": "→ 送信", "reply": "← 返答", "stop": "■ 停止", "start": "▶ 開始", "done": "✔ 終了", "route": "◆ 行き先"}[kind]; head != "" {
		pick := func(keys ...string) string {
			for _, k := range keys {
				if s, _ := values[k].(string); s != "" {
					return s
				}
			}
			return ""
		}
		err = errors.Join(err, p.append("transcript.md", fmt.Sprintf("\n## %s %s（%s）\n\n%s\n", head, pick("to", "from"), at, pick("text", "reason"))))
	}
	p.logged = errors.Join(p.logged, err)
}

func (p *Program) append(name, text string) error {
	f, err := p.dir.OpenFile(filepath.Join(p.run, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

func isoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00") }

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SetStop places the stop file of a case or, for a person who has checked what
// happened to the last request, removes it.
func SetStop(cases, id string, stop bool) error {
	store, err := casestore.Open(cases, id)
	if err != nil {
		return err
	}
	defer store.Close()
	folder, err := os.OpenRoot(filepath.Join(cases, id))
	if err != nil {
		return err
	}
	defer folder.Close()
	if !stop {
		if err = folder.Remove("relay/STOP"); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err = folder.MkdirAll("relay", 0700); err != nil {
		return err
	}
	f, err := folder.OpenFile("relay/STOP", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil // Keep what it says about an unconfirmed request.
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(isoNow())
	return errors.Join(err, f.Close())
}
