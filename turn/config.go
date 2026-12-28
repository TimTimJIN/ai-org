package turn

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

type Config struct {
	Data      string `json:"data"`
	Local     string `json:"local"`
	RootCase  string `json:"root_case"`
	ChildCase string `json:"child_case"`
	CodexHold string `json:"codex_hold"`
	Thread    string `json:"thread"`
	// Schedules are the ones that share the board, in order.
	Schedules []Schedule `json:"schedules"`
}

var caseID = regexp.MustCompile(`^case-[0-9a-f]{32}$`)
var uuid = regexp.MustCompile(`(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var scheduleName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var cronText = regexp.MustCompile(`^[0-9*/,-]+( [0-9*/,-]+){4}$`)
var invalid = errors.New("入力が不正です")

func (c Config) valid() bool {
	for i, s := range c.Schedules {
		if !scheduleName.MatchString(s.Name) || !cronText.MatchString(s.Cron) || c.schedule(s.Name) != i {
			return false
		}
	}
	return len(c.Schedules) > 0 && filepath.IsAbs(c.Data) && filepath.IsAbs(c.Local) && !strings.ContainsRune(c.Data+c.Local, 0) && caseID.MatchString(c.RootCase) && caseID.MatchString(c.ChildCase) && uuid.MatchString(c.CodexHold) && uuid.MatchString(c.Thread)
}

func LoadConfig(path string) (Config, error) {
	var c Config
	if !filepath.IsAbs(path) {
		return c, invalid
	}
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) || !json.Valid(b) {
		return c, invalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if tok, _ := d.Token(); tok != json.Delim('{') {
		return c, invalid
	}
	fields := map[string]any{"data": &c.Data, "local": &c.Local, "root_case": &c.RootCase, "child_case": &c.ChildCase, "codex_hold": &c.CodexHold, "thread": &c.Thread, "schedules": &c.Schedules}
	for d.More() {
		k, _ := d.Token()
		name, _ := k.(string)
		dst := fields[name]
		if dst == nil || d.Decode(dst) != nil {
			return Config{}, invalid
		}
		delete(fields, name)
	}
	if len(fields) != 0 || !c.valid() {
		return Config{}, invalid
	}
	return c, nil
}

func (c Config) dir() string { return filepath.Join(c.Data, "cases", c.RootCase, "outputs", "run") }
func (c Config) hold(id string) string {
	return filepath.Join(c.Data, "autopilot", "holds", id+".json")
}
func (c Config) stop(id string) string { return filepath.Join(c.Data, "cases", id, "relay", "STOP") }
func (c Config) lease() string         { return filepath.Join(c.Local, "claude-lead", "chat.toml") }
