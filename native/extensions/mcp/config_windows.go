package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Config is the setup of the owner-only server: one outside owner, one local
// client, desktop work that needs an approval each. Every other setup of the
// Python server, a paid API among them, is refused. Unknown and repeated names
// are refused too, because a misspelt limit would silently not apply.
type Config struct {
	Data, State   string
	Port          int
	Projects      map[string]ProjectPolicy
	Clients       map[string]OfflineClient
	Profiles      map[string]ResearchProfile
	Owner         OwnerPolicy
	Operations    []string // What the owner may ask for, each time approved.
	Authenticator bool
	Binding       string // Approvals end when the owner or the operations change.
}
type ProjectPolicy struct {
	Profiles    []string
	Daily       int
	ShareStatus bool
}
type ResearchProfile struct {
	Enabled, SavedLogin             bool
	MaxReviews, MaxMinutes, MaxTurn int
}

var (
	baseScopes = []string{"cases:read", "cases:write", "research:run", "artifacts:read", "cases:control"}
	operations = []string{"claude_app", "gemini_app", "research", "codex", "claude_code", "excel", "powerpoint", "browser"}
)

const operationScope = "pc:run"

// LoadConfig reads the file of the Python server.
func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := parseConfig(raw)
	if err != nil {
		return nil, fmt.Errorf("MCP の設定が不正です：%w", err)
	}
	if info, err := os.Stat(filepath.Join(c.Data, "cases")); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("MCP の設定が不正です：data に cases フォルダーがありません")
	}
	return c, nil
}

func parseConfig(raw []byte) (*Config, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if len(raw) > maxConfig || !validRecord(raw) {
		return nil, fmt.Errorf("JSON を読めません")
	}
	c := &Config{Clients: map[string]OfflineClient{}, Projects: map[string]ProjectPolicy{}, Profiles: map[string]ResearchProfile{}}
	version, public, remote := 0, "", false
	var owner, pc json.RawMessage
	err := exact(raw, "全体", []string{"schema_version", "data", "state", "public_url", "port", "projects", "clients", "profiles", "auth0", "pc", "remote_only"}, map[string]any{
		"schema_version": &version, "data": &c.Data, "state": &c.State, "public_url": &public, "port": &c.Port, "remote_only": &remote, "auth0": &owner, "pc": &pc,
		"profiles": named(c.Profiles, parseProfile), "projects": named(c.Projects, parseProject), "clients": named(c.Clients, parseClient)})
	if err != nil {
		return nil, err
	}
	if version != 1 || !remote || !filepath.IsAbs(c.Data) || !filepath.IsAbs(c.State) || public != fmt.Sprintf("http://127.0.0.1:%d", c.Port) {
		return nil, fmt.Errorf("版・場所・接続先のどれかが、所有者専用の設定ではありません")
	}
	if err = c.parseOwner(owner); err != nil {
		return nil, err
	}
	if err = c.parsePC(pc); err != nil {
		return nil, err
	}
	for name, p := range c.Projects {
		for _, profile := range p.Profiles {
			if _, ok := c.Profiles[profile]; !ok {
				return nil, fmt.Errorf("projects.%s：profiles に未登録の名前があります", name)
			}
		}
	}
	if _, ok := c.Projects[c.Clients[c.Owner.LocalClient].Project]; !ok || len(c.Clients) != 1 {
		return nil, fmt.Errorf("clients は、登録済みの project を持つ1件だけにしてください")
	}
	if _, err = c.Verifier(); err != nil {
		return nil, fmt.Errorf("auth0：所有者の指定が不正か、clients より広い権限です")
	}
	if c.Binding, err = binding(owner, pc, public); err != nil {
		return nil, err
	}
	return c, nil
}

// Verifier leaves out the operations: a token never grants them.
func (c *Config) Verifier() (*OwnerVerifier, error) {
	return NewOwnerVerifier(c.Port, c.Owner, c.Clients)
}

func (c *Config) parseOwner(raw []byte) error {
	o, required := &c.Owner, []string{"domain", "client_id", "owner_hash", "local_client", "scopes"}
	if err := exact(raw, "auth0", required, map[string]any{"domain": &o.Domain, "client_id": &o.ClientID, "owner_hash": &o.OwnerHash, "local_client": &o.LocalClient, "scopes": &o.Scopes}); err != nil {
		return err
	}
	if !contains(o.Scopes, baseScopes) {
		return fmt.Errorf("auth0：scopes が足りません")
	}
	return nil
}

func (c *Config) parsePC(raw []byte) error {
	client, approval := "", false
	if err := exact(raw, "pc", []string{"client", "operations", "remote_approval"}, map[string]any{"client": &client, "operations": &c.Operations, "remote_approval": &approval, "authenticator": &c.Authenticator}); err != nil {
		return err
	}
	if !approval || client != c.Owner.LocalClient || len(c.Operations) == 0 || !contains(operations, c.Operations) {
		return fmt.Errorf("pc：1件ごとの承認・同じ利用者・決まった操作だけを指定してください")
	}
	return nil
}

func parseProject(raw []byte) (ProjectPolicy, error) {
	p := ProjectPolicy{Daily: 20}
	err := exact(raw, "projects", []string{"profiles"}, map[string]any{"profiles": &p.Profiles, "max_jobs_per_day": &p.Daily, "share_status_text": &p.ShareStatus})
	if err == nil && (p.Daily < 1 || p.Daily > 100) {
		err = fmt.Errorf("projects：max_jobs_per_day は1〜100です")
	}
	return p, err
}

func parseClient(raw []byte) (OfflineClient, error) {
	var c OfflineClient
	var redirects []string // Checked like before, but this server never redirects.
	err := exact(raw, "clients", []string{"project", "enabled", "scopes", "redirect_uris"}, map[string]any{"project": &c.Project, "enabled": &c.Enabled, "scopes": &c.Scopes, "redirect_uris": &redirects, "continuous_refresh": &c.Continuous})
	if err == nil && (!c.Enabled || !slices.Contains(c.Scopes, operationScope) || !contains(append([]string{operationScope}, baseScopes...), c.Scopes)) {
		err = fmt.Errorf("clients：有効で、pc:run と既知の権限だけを持つ必要があります")
	}
	for _, redirect := range redirects {
		if u, e := url.Parse(redirect); err == nil && (e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.ContainsAny(redirect, "?#")) {
			err = fmt.Errorf("clients：redirect_uris は https の宛先だけです")
		}
	}
	if err == nil && len(redirects) == 0 {
		err = fmt.Errorf("clients：redirect_uris が空です")
	}
	return c, err
}

func parseProfile(raw []byte) (ResearchProfile, error) {
	p := ResearchProfile{MaxReviews: 2, MaxMinutes: 30, MaxTurn: 10}
	cli := func(raw []byte) error {
		mode := ""
		if err := exact(raw, "profiles", []string{"mode"}, map[string]any{"mode": &mode}); err != nil {
			return err
		}
		if mode != "claude-cli" {
			return fmt.Errorf("profiles：対応しているのは claude-cli だけです（有料の API は使いません）")
		}
		return nil
	}
	err := exact(raw, "profiles", []string{"author", "reviewer"}, map[string]any{"enabled": &p.Enabled, "use_saved_login": &p.SavedLogin,
		"max_reviews": &p.MaxReviews, "max_minutes": &p.MaxMinutes, "turn_minutes": &p.MaxTurn, "author": cli, "reviewer": cli})
	if err == nil && (p.MaxReviews < 1 || p.MaxReviews > 4 || p.MaxMinutes < 1 || p.MaxMinutes > 120 || p.MaxTurn < 1 || p.MaxTurn > p.MaxMinutes) {
		err = fmt.Errorf("profiles：回数か時間の上限が範囲外です")
	}
	return p, err
}

const maxConfig = 1 << 20

// exact reads an object whose names are all known, spelt exactly, present once
// and never null. A target is a pointer or a func([]byte) error.
func exact(raw []byte, where string, required []string, targets map[string]any) error {
	fail := func(name string) error { return fmt.Errorf("%s の項目 %q が不正です", where, name) }
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return fail("")
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		name, _ := t.(string)
		target, known := targets[name]
		var value json.RawMessage
		if err != nil || !known || seen[name] || d.Decode(&value) != nil || string(value) == "null" {
			return fail(name)
		}
		seen[name] = true
		if read, ok := target.(func([]byte) error); ok {
			if err = read(value); err != nil {
				return err
			}
		} else if json.Unmarshal(value, target) != nil || !clean(target) {
			return fail(name)
		}
	}
	for _, name := range required {
		if !seen[name] {
			return fail(name)
		}
	}
	return nil
}

// clean refuses a list with an empty name, which is also how null reads.
func clean(target any) bool {
	list, ok := target.(*[]string)
	return !ok || !slices.Contains(*list, "")
}

// named reads an object of entries, each under a plain name.
func named[T any](into map[string]T, parse func([]byte) (T, error)) func([]byte) error {
	return func(raw []byte) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		if t, err := d.Token(); err != nil || t != json.Delim('{') {
			return fmt.Errorf("名前ごとの一覧ではない項目があります")
		}
		for d.More() {
			t, err := d.Token()
			name, _ := t.(string)
			var value json.RawMessage
			if _, twice := into[name]; err != nil || twice || !projectID.MatchString(name) || d.Decode(&value) != nil {
				return fmt.Errorf("名前 %q が不正か重複しています", name)
			}
			entry, err := parse(value)
			if err != nil {
				return err
			}
			into[name] = entry
		}
		return nil
	}
}

func contains(all, some []string) bool {
	return !slices.ContainsFunc(some, func(s string) bool { return !slices.Contains(all, s) })
}

// binding is the SHA-256 of the Python server's json.dumps(sort_keys=True), so
// that what was enrolled there stays valid. All text in it is plain ASCII.
func binding(owner, pc json.RawMessage, public string) (string, error) {
	var parts [2]any
	if json.Unmarshal(owner, &parts[0]) != nil || json.Unmarshal(pc, &parts[1]) != nil {
		return "", ErrArguments
	}
	return accessProof(pyJSON([]any{parts[0], parts[1], public})), nil
}

func pyJSON(v any) string {
	var items []string
	switch v := v.(type) {
	case string:
		return legacyString(v)
	case []any:
		for _, item := range v {
			items = append(items, pyJSON(item))
		}
		return "[" + strings.Join(items, ", ") + "]"
	case map[string]any:
		names := make([]string, 0, len(v))
		for name := range v {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			items = append(items, pyJSON(name)+": "+pyJSON(v[name]))
		}
		return "{" + strings.Join(items, ", ") + "}"
	}
	b, _ := json.Marshal(v)
	return string(b)
}
