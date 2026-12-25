package catalog

import (
	"ai-org/native/internal/casestore"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

// AcceptanceFile holds what was checked for each condition of TASK.json.
const AcceptanceFile = "outputs/acceptance.json"

// The verdicts. Only Met passes. Whatever cannot be shown is Unverified.
const (
	Met        = "達成"
	Unmet      = "未達"
	Unverified = "未確認"
)

// Evidence supports one part of a condition, quoted word for word. The quotes together
// must cover the whole condition, so that no requirement in it is passed over.
type Evidence struct {
	Part   string `json:"part"`
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Shows  string `json:"shows"` // What in the file supports the condition.
}

type ConditionRecord struct {
	Condition string     `json:"condition"` // Exactly as TASK.json has it.
	Result    string     `json:"result"`    // met, unmet or unverified
	CheckedBy string     `json:"checked_by"`
	Subject   string     `json:"subject"` // The version that was checked, such as a commit.
	Evidence  []Evidence `json:"evidence"`
	Remaining string     `json:"remaining"` // What is not checked yet. Not empty means not met.
}

type AcceptanceRecord struct {
	Version    int               `json:"schema_version"`
	Conditions []ConditionRecord `json:"conditions"`
}

type Verdict struct {
	Condition string   `json:"condition"`
	Verdict   string   `json:"verdict"`
	Subject   string   `json:"subject"`
	Reasons   []string `json:"reasons"`
	Files     []string `json:"files"`
}

type Acceptance struct {
	Case       string    `json:"case"`
	Title      string    `json:"title"`
	Verdict    string    `json:"verdict"`
	Criteria   string    `json:"criteria_sha256"` // Of the text that was judged.
	Conditions []Verdict `json:"conditions"`
	Notes      []string  `json:"notes"`
}

// Conditions splits the text of the acceptance criteria into sentences and lines.
// A sentence end inside brackets does not split.
func Conditions(text string) (out []string) {
	var b strings.Builder
	depth := 0
	flush := func() {
		s := trim(b.String())
		s = trim(s[len(listMark.FindString(s)):])
		if strings.Trim(s, "。 ") != "" {
			out = append(out, s)
		}
		b.Reset()
		depth = 0
	}
	for _, r := range text {
		if r == '\n' {
			flush()
			continue
		}
		b.WriteRune(r)
		switch r {
		case '（', '(', '「', '『':
			depth++
		case '）', ')', '」', '』':
			depth = max(0, depth-1)
		case '。':
			if depth == 0 {
				flush()
			}
		}
	}
	flush()
	return out
}

// AcceptanceTemplate is an empty record for the present conditions.
func AcceptanceTemplate(text string) AcceptanceRecord {
	r := AcceptanceRecord{Version: 1, Conditions: []ConditionRecord{}}
	for _, c := range Conditions(text) {
		r.Conditions = append(r.Conditions, ConditionRecord{Condition: c, Result: "unverified", Evidence: []Evidence{}})
	}
	return r
}

// uniqueKeys reports whether no object in the document names a key twice. The decoder
// matches keys without regard to case and would keep only the last value.
func uniqueKeys(d *json.Decoder) bool {
	t, err := d.Token()
	if err != nil {
		return false
	}
	open, ok := t.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if open == '{' {
			t, err := d.Token()
			key, _ := t.(string)
			if key = strings.ToLower(key); err != nil || seen[key] {
				return false
			}
			seen[key] = true
		}
		if !uniqueKeys(d) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func acceptanceRecord(s *casestore.Store) (r AcceptanceRecord, err error) {
	raw, err := s.SourceText(AcceptanceFile)
	if err != nil {
		return r, err
	}
	raw = bytes.TrimPrefix(raw, []byte("\ufeff"))
	bad := errors.New("記録の形式が不正です。")
	if !utf8.Valid(raw) || !ValidJSONEscapes(raw) || !uniqueKeys(json.NewDecoder(bytes.NewReader(raw))) {
		return r, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || r.Version != 1 {
		return AcceptanceRecord{}, bad
	}
	if _, err := d.Token(); err != io.EOF {
		return AcceptanceRecord{}, bad
	}
	return r, nil
}

// uncovered returns what is left of a condition without its quoted parts. Marks between
// the parts need no evidence.
func uncovered(condition string, evidence []Evidence) string {
	covered := make([]bool, len(condition))
	for _, e := range evidence {
		if i := strings.Index(condition, e.Part); i >= 0 {
			for j := range len(e.Part) {
				covered[i+j] = true
			}
		}
	}
	var rest strings.Builder
	for i, r := range condition {
		inNumber := r == ',' && i > 0 && i+1 < len(condition) && digits.MatchString(condition[i-1:i+2])
		if !covered[i] && (inNumber || !strings.ContainsRune(between+"。.「」『』（）() 　\t", r)) {
			rest.WriteRune(r)
		}
	}
	return rest.String()
}

// Marks that join requirements. A quote may not reach over one.
// ! ? and / also stand inside values such as != and km/h, so they need evidence.
const between = "、，,､・･／；;！？\n"

var digits = regexp.MustCompile(`([0-9]),([0-9])`)

func balanced(s string) bool {
	depth := 0
	for _, r := range s {
		if strings.ContainsRune("（(「『", r) {
			depth++
		} else if strings.ContainsRune("）)」』", r) {
			if depth--; depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

// checkEvidence says why a file does not support a condition. Empty means that it is
// the file that was recorded.
func checkEvidence(s *casestore.Store, condition string, e Evidence) (name, problem string) {
	name = e.File
	switch {
	case trim(e.Part) == "" || !strings.Contains(condition, e.Part):
		return name, "条件のどの部分の根拠か、条件の文からの引用がない"
	case strings.Count(condition, e.Part) > 1:
		return name, "引用が条件の文に複数ある。前後を含めて1か所に決まるようにする"
	case strings.ContainsAny(digits.ReplaceAllString(strings.TrimRight(e.Part, "。"), "$1$2"), between+"。"):
		return name, "1つの引用に複数の要求がある可能性がある。区切りの記号で分けて根拠を付ける"
	}
	if trim(e.Shows) == "" {
		return name, "根拠が何を示すかの記載がない"
	}
	full, f, err := s.OpenSource(e.File)
	if err != nil {
		return name, "根拠のファイルを開けない"
	}
	defer f.Close()
	if lower := strings.ToLower(full); !strings.HasPrefix(lower, "outputs/") || lower == AcceptanceFile {
		return full, "根拠は outputs の中の、この記録以外のファイルにする"
	}
	h := sha256.New()
	switch n, err := io.Copy(h, f); {
	case err != nil:
		return full, "根拠のファイルを読めない"
	case n == 0:
		return full, "根拠のファイルが空"
	case hex.EncodeToString(h.Sum(nil)) != strings.ToLower(e.SHA256):
		return full, "確認した後に根拠のファイルが変わった、またはハッシュの記録がない"
	}
	return full, ""
}

func judge(s *casestore.Store, condition string, records []ConditionRecord) Verdict {
	v := Verdict{Condition: condition, Verdict: Unverified, Reasons: []string{}, Files: []string{}}
	why := func(reason string) { v.Reasons = append(v.Reasons, reason) }
	var found []ConditionRecord
	for _, r := range records {
		if r.Condition == condition {
			found = append(found, r)
		}
	}
	if len(found) == 0 {
		why("この条件の確認記録がない")
		return v
	}
	for _, r := range found {
		if r.Result == "unmet" { // One failure counts, whatever else is recorded.
			v.Verdict = Unmet
		}
	}
	if len(found) > 1 {
		why("同じ条件の記録が複数ある")
		return v
	}
	r := found[0]
	v.Subject = trim(r.Subject)
	switch r.Result {
	case "met", "unverified", "unmet":
	default:
		why("結果の値が不正（met / unmet / unverified）")
	}
	if r.Result == "unverified" {
		why("まだ確認していない")
	}
	if trim(r.CheckedBy) == "" {
		why("確認した担当の記載がない")
	}
	if v.Subject == "" {
		why("確認した対象の版（コミットなど）の記載がない")
	}
	if rest := trim(r.Remaining); rest != "" {
		why("残り：" + rest)
	}
	if !balanced(condition) {
		why("条件の文のかっこが対応せず、区切りを決められない")
	}
	if len(r.Evidence) == 0 {
		why("根拠のファイルがない")
	} else if rest := uncovered(condition, r.Evidence); rest != "" {
		why("根拠のない部分がある：" + rest)
	}
	for _, e := range r.Evidence {
		name, problem := checkEvidence(s, condition, e)
		if problem != "" {
			why(problem + "（" + name + "）")
			continue
		}
		v.Files = append(v.Files, name)
	}
	if r.Result == "met" && len(v.Reasons) == 0 {
		v.Verdict = Met
	}
	return v
}

// Acceptance matches every condition of the case with its recorded evidence. It reads
// only: it neither accepts the case nor replaces a review or an approval, and it cannot
// tell whether the evidence is true.
func (c Catalog) Acceptance(id string) (Acceptance, error) {
	s, err := casestore.Open(c.Cases, id)
	if err != nil {
		return Acceptance{}, err
	}
	defer s.Close()
	t, err := task(s)
	if err != nil {
		return Acceptance{}, err
	}
	out := Acceptance{Case: id, Title: t["title"].(string), Verdict: Unverified, Criteria: fmt.Sprintf("%x", sha256.Sum256([]byte(t["acceptance"].(string)))), Conditions: []Verdict{}, Notes: []string{}}
	record, err := acceptanceRecord(s)
	switch {
	case errors.Is(err, os.ErrNotExist):
		out.Notes = append(out.Notes, "確認の記録（"+AcceptanceFile+"）がまだありません。")
	case err != nil:
		out.Notes = append(out.Notes, "確認の記録（"+AcceptanceFile+"）を読めません（"+err.Error()+"）。")
	}
	dropped := false // A condition that was not met may not vanish into a pass.
	subjects := map[string]bool{}
	current := map[string]int{}
	for _, condition := range Conditions(t["acceptance"].(string)) {
		current[condition]++
	}
	count := map[string]int{}
	for _, condition := range Conditions(t["acceptance"].(string)) {
		v := judge(s, condition, record.Conditions)
		if current[condition] > 1 {
			v.Reasons = append(v.Reasons, "同じ文の条件が複数あり、どれを確認したか決められない")
			if v.Verdict == Met {
				v.Verdict = Unverified
			}
		}
		count[v.Verdict]++
		subjects[v.Subject] = true
		out.Conditions = append(out.Conditions, v)
	}
	for _, r := range record.Conditions {
		if current[r.Condition] == 0 {
			dropped = dropped || r.Result != "met"
			out.Notes = append(out.Notes, "いまの完成条件にない記録です（条件が変わった可能性）："+r.Condition)
		}
	}
	switch {
	case len(out.Conditions) == 0:
		out.Notes = append(out.Notes, "完成条件が書かれていないため、判定できません。")
	case count[Unmet] > 0:
		out.Verdict = Unmet
	case dropped:
		out.Notes = append(out.Notes, "達成していなかった条件が完成条件からなくなっています。外してよいか確かめ、記録を直してください。")
	case len(subjects) > 1:
		out.Notes = append(out.Notes, "条件ごとに確認した版が違います。全部の条件を同じ版で確かめてください。")
	case count[Met] == len(out.Conditions):
		out.Verdict = Met
	}
	return out, nil
}

// Criteria returns the text of the acceptance criteria.
func (c Catalog) Criteria(id string) (string, error) {
	t, err := c.Read(id)
	if err != nil {
		return "", err
	}
	return t["acceptance"].(string), nil
}
