package allocate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type Config struct {
	SchemaVersion int     `json:"schema_version"`
	Agents        []Agent `json:"agents"`
	Usage         []Usage `json:"usage"`
}

type Agent struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	State string   `json:"state"`
	Roles []string `json:"roles"`
}

type Usage struct {
	Agent       string    `json:"agent"`
	Window      string    `json:"window"`
	UsedPercent int       `json:"used_percent"`
	ReadAt      time.Time `json:"read_at"`
	ResetsAt    time.Time `json:"resets_at"`
}

var idPattern = regexp.MustCompile("^[a-z0-9-]{1,40}$")
var timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-2][0-9]:[0-5][0-9]:[0-5][0-9](\.[0-9]+)?([Zz]|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

// Consume each exact key once. The caller has checked JSON syntax.
func object(raw []byte, fields map[string]any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, _ := d.Token(); tok != json.Delim('{') {
		return fmt.Errorf("オブジェクトが必要です")
	}
	for d.More() {
		tok, _ := d.Token()
		key, ok := tok.(string)
		if !ok || fields[key] == nil {
			return fmt.Errorf("未知または重複した項目 %q", key)
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, fields[key]) != nil {
			return fmt.Errorf("%s の値が不正です", key)
		}
		delete(fields, key)
	}
	if len(fields) != 0 {
		return fmt.Errorf("必須項目が不足しています")
	}
	return nil
}

func parseTime(s string) (time.Time, error) {
	if !timestamp.MatchString(s) {
		return time.Time{}, fmt.Errorf("RFC 3339 形式が必要です")
	}
	return time.ParseInLocation(time.RFC3339, strings.ToUpper(s), time.UTC)
}

func Parse(raw []byte) (Config, error) {
	if len(raw) > 256*1024 || !utf8.Valid(raw) || !json.Valid(raw) {
		return Config{}, fmt.Errorf("256KB 以内の UTF-8 JSON が必要です")
	}
	var c Config
	var agents, usage []json.RawMessage
	if err := object(raw, map[string]any{"schema_version": &c.SchemaVersion, "agents": &agents, "usage": &usage}); err != nil {
		return Config{}, err
	}
	if c.SchemaVersion != 1 || len(agents) < 1 || len(agents) > 20 || len(usage) > 100 {
		return Config{}, fmt.Errorf("版または担当者・利用枠の件数が不正です")
	}
	ids := map[string]bool{}
	for i, row := range agents {
		var a Agent
		if err := object(row, map[string]any{"id": &a.ID, "name": &a.Name, "state": &a.State, "roles": &a.Roles}); err != nil {
			return Config{}, fmt.Errorf("agents[%d]: %w", i, err)
		}
		if !idPattern.MatchString(a.ID) || ids[a.ID] || strings.TrimSpace(a.Name) == "" || (a.State != "ready" && a.State != "trial" && a.State != "off") {
			return Config{}, fmt.Errorf("agents[%d] の識別子、名前または状態が不正です", i)
		}
		ids[a.ID] = true
		allowed := map[string]bool{"implement": true, "review": true}
		if len(a.Roles) == 0 {
			return Config{}, fmt.Errorf("%s に役割がありません", a.ID)
		}
		for _, role := range a.Roles {
			if !allowed[role] {
				return Config{}, fmt.Errorf("%s の役割が不正または重複しています", a.ID)
			}
			delete(allowed, role)
		}
		c.Agents = append(c.Agents, a)
	}
	seen := map[[2]string]bool{}
	c.Usage = make([]Usage, 0, len(usage))
	for i, row := range usage {
		var u Usage
		var read, reset string
		if err := object(row, map[string]any{"agent": &u.Agent, "window": &u.Window, "used_percent": &u.UsedPercent, "read_at": &read, "resets_at": &reset}); err != nil {
			return Config{}, fmt.Errorf("usage[%d]: %w", i, err)
		}
		key := [2]string{u.Agent, u.Window}
		if !ids[u.Agent] || strings.TrimSpace(u.Window) == "" || seen[key] || u.UsedPercent < 0 || u.UsedPercent > 100 {
			return Config{}, fmt.Errorf("usage[%d] の担当者、枠または使用率が不正です", i)
		}
		seen[key] = true
		start, e1 := parseTime(read)
		end, e2 := parseTime(reset)
		if e1 != nil || e2 != nil || !end.After(start) {
			return Config{}, fmt.Errorf("usage[%d] の日時または順序が不正です", i)
		}
		u.ReadAt, u.ResetsAt = start, end
		c.Usage = append(c.Usage, u)
	}
	return c, nil
}
