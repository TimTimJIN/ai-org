package catalog

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Attention is one thing that waits for the owner. It is for display only: it never
// authorizes an operation, and Next is advice, not a command that was run.
type Attention struct {
	Rank   int    `json:"-"`
	Kind   string `json:"kind"`
	Case   string `json:"case,omitempty"`
	Draft  string `json:"draft,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Next   string `json:"next"`
}

// Ranks order the list: what stops everything comes first.
const (
	RankStop = iota
	RankDecision
	RankPause
	RankHold
	RankComment
	RankClaim
	RankDraft
	RankRecord
)

// A claim held for longer than this is worth a look. It is never taken away.
const longClaim = 12 * time.Hour

// Only the start of STATUS.md is current; a long one keeps its history below.
const statusHead = 64 << 10

var decisionHeading = regexp.MustCompile(`^##+\s*(?:利用者の判断待ち|判断待ち|未解決事項（利用者の判断・操作）)\s*$`)
var similarHeading = regexp.MustCompile(`^#+.*(?:判断待ち|利用者の判断)`)
var listMark = regexp.MustCompile(`^(?:[-*・]|[0-9]+[.．)])\s*`)

var settled = regexp.MustCompile(`^(?:[（(]済[）)。、，：:,]|\[[xX]\]|~~[^~]+~~[。.]?$)`)

// A settled entry that may still ask something stays in the list.
var unsure = regexp.MustCompile(`未|[?？]|待ち|要確認|確認(?:が|は)?必要|保留|検討|宿題|ください|どちら|か(?:[。、，,）)]|$)|\[ \]`)
var nothing = regexp.MustCompile(`^(?:なし|無し|ありません)[。.]?$`)

// decisions returns the open entries of the first list of decisions in STATUS.md, and
// why that may not be all of them. Later lists are history. cut says that the text ends
// before the file does.
func decisions(text string, cut bool) (out []string, doubt string) {
	found, whole := false, false
	inside, begun, done := false, false, ""
	for _, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.HasPrefix(line, "#") {
			if inside {
				whole = true
				break
			}
			inside = decisionHeading.MatchString(line)
			found = found || inside
			if !inside && similarHeading.MatchString(line) {
				doubt = "判断待ちに似た見出しがあります。"
			}
			continue
		}
		text := strings.TrimLeft(line, " \t")
		if !inside || text == "" {
			continue
		}
		if begun && text != line { // It says more about the entry above.
			if done != "" && unsure.MatchString(text) {
				out, done = append(out, done), ""
			}
			continue
		}
		begun, done = true, ""
		entry := strings.TrimSpace(text[len(listMark.FindString(text)):])
		if entry == "" || nothing.MatchString(entry) {
			continue
		}
		if settled.MatchString(entry) && !unsure.MatchString(entry) {
			done = entry
			continue
		}
		out = append(out, entry)
	}
	switch {
	case found && (whole || !cut):
		return out, ""
	case cut:
		doubt = "文書が長く、判断待ちを最後まで読めません。"
	}
	return out, doubt
}

func statusStart(s *casestore.Store) (text string, cut bool, err error) {
	_, f, err := s.OpenSource("STATUS.md")
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, statusHead+1))
	if err != nil {
		return "", false, err
	}
	if cut = len(raw) > statusHead; cut { // Do not end inside a line.
		raw = raw[:strings.LastIndexByte(string(raw[:statusHead]), '\n')+1]
	}
	if !utf8.Valid(raw) {
		return "", false, errors.New("STATUS.md の文字コードが不正です。")
	}
	return string(raw), cut, nil
}

func (c Catalog) caseAttention(id, title string, now time.Time) (out []Attention) {
	add := func(rank int, kind, detail, next string) {
		out = append(out, Attention{Rank: rank, Kind: kind, Case: id, Title: title, Detail: detail, Next: next})
	}
	broken := func(what string, err error) {
		add(RankRecord, "記録の確認", what+"を読めません（"+err.Error()+"）。", "AIに、この案件の記録の確認を頼む。")
	}
	s, err := casestore.Open(c.Cases, id)
	if err != nil {
		broken("案件", err)
		return
	}
	defer s.Close()
	switch v, err := editing.New(s).Observe(); {
	case err != nil:
		broken("編集権・停止の記録", err)
	case v.Phase == "pending":
		add(RankPause, "停止要求中", "担当の停止報告を待っています。", "担当AIが止まらないときは、担当の会話を確認する。")
	case v.State == "paused":
		add(RankPause, "停止中", "利用者が止めた案件です。", "再開するときは、案件画面で方針を書いて再開する。")
	case v.Owner != nil && v.Needs:
		add(RankPause, "再開待ち", "担当がまだ再開の方針を確認していません。", "担当の会話に続行を伝える。")
	case v.Owner != nil && v.Since != nil:
		since, err := time.Parse(time.RFC3339Nano, *v.Since)
		if err != nil {
			broken("編集権を取った時刻", err)
		} else if held := now.Sub(since); held > longClaim {
			add(RankClaim, "長い編集権", fmt.Sprintf("%s が%d時間持ったままです。", *v.Owner, int(held.Hours())), "担当の会話が動いているか確認する。終わっていれば、AIに復旧を頼む。")
		}
	}
	if text, cut, err := statusStart(s); err != nil {
		broken("STATUS.md", err)
	} else {
		list, doubt := decisions(text, cut)
		for _, d := range list {
			add(RankDecision, "判断待ち", d, "担当AIに答えを伝える。")
		}
		if doubt != "" {
			add(RankRecord, "記録の確認", doubt, "AIに、STATUS.md の先頭に「## 利用者の判断待ち」を設けるよう頼む。")
		}
	}
	comments, warnings, err := feedback(s)
	if err != nil {
		broken("コメント", err)
	}
	open := 0
	for _, r := range comments {
		if r["report"] == nil {
			open++
		}
	}
	if open -= len(warnings); open > 0 {
		add(RankComment, "未反映のコメント", fmt.Sprintf("反映の報告がないコメントが%d件あります。", open), "担当AIに反映を頼む。")
	}
	if len(warnings) > 0 {
		broken("コメントの反映報告", errors.New(strings.Join(warnings, "、")))
	}
	return
}

// Entries lists a folder that may be missing. Windows reports a file in its place as
// missing too, so a failure counts as missing only if there is nothing by that name.
func Entries(path string) ([]os.DirEntry, error) {
	list, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, there := os.Lstat(path); errors.Is(there, os.ErrNotExist) {
			return nil, nil
		}
	}
	return list, err
}

func (c Catalog) draftAttention() (out []Attention) {
	key := ""
	broken := func(detail string) {
		out = append(out, Attention{Rank: RankRecord, Kind: "記録の確認", Draft: key, Title: "受信箱", Detail: detail, Next: "AIに、受信箱の確認を頼む。"})
	}
	entries, err := Entries(filepath.Join(filepath.Dir(c.Cases), "inbox"))
	if err != nil {
		broken("受信箱を読めません（" + err.Error() + "）。")
		return
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !recordID.MatchString(name) {
			continue
		}
		key = name
		if _, err := os.Lstat(filepath.Join(c.Cases, "case-"+key)); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			broken("下書きが案件になったか確かめられません。")
			continue
		}
		raw, err := casestore.ReadDraft(c.Cases, key)
		if err != nil {
			broken("下書きを読めません。")
			continue
		}
		fields, err := ParseDraft(raw)
		if err != nil {
			broken("下書きの形式が不正です。")
			continue
		}
		out = append(out, Attention{Rank: RankDraft, Kind: "未確定の下書き", Draft: key, Title: fields["title"], Detail: "案件になっていない下書きです。", Next: "案件にするか、使わないかをAIに伝える。"})
	}
	return
}

// Attention lists everything that waits for the owner, the most urgent first. It changes
// nothing. What cannot be read is an entry of its own, so that an empty list means that
// everything was read.
func (c Catalog) Attention(now time.Time) ([]Attention, error) {
	data, err := c.Search("")
	if err != nil {
		return nil, err
	}
	out := []Attention{}
	for _, w := range data["warnings"].([]string) {
		id, _, _ := strings.Cut(w, " ")
		out = append(out, Attention{Rank: RankRecord, Kind: "記録の確認", Case: id, Title: id, Detail: "案件の記録を読めません。", Next: "AIに、この案件の記録の確認を頼む。"})
	}
	for _, r := range data["cases"].([]Record) {
		out = append(out, c.caseAttention(r["id"].(string), r["title"].(string), now)...)
	}
	out = append(out, c.draftAttention()...)
	SortAttention(out)
	return out, nil
}

func SortAttention(list []Attention) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Rank < list[j].Rank })
}
