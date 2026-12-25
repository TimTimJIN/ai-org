package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// configText is a complete setup. Tests replace parts of it.
func configText(data string) string {
	quoted, _ := json.Marshal(data)
	return `{"schema_version":1,"data":` + string(quoted) + `,"state":"C:\\state","public_url":"http://127.0.0.1:8766","port":8766,"remote_only":true,` +
		`"projects":{"project":{"profiles":["claude"]}},` +
		`"clients":{"alpha":{"project":"project","enabled":true,"redirect_uris":["https://example.com/back"],"scopes":["cases:read","cases:write","research:run","artifacts:read","cases:control","pc:run"],"continuous_refresh":true}},` +
		`"profiles":{"claude":{"enabled":true,"author":{"mode":"claude-cli"},"reviewer":{"mode":"claude-cli"},"max_reviews":2,"max_minutes":30,"turn_minutes":10,"use_saved_login":true}},` +
		`"pc":{"client":"alpha","operations":["excel","browser"],"remote_approval":true,"authenticator":true},` +
		`"auth0":{"domain":"test.invalid.auth0.com","client_id":"only-this-client","owner_hash":"` + strings.Repeat("a", 64) + `","local_client":"alpha","scopes":["cases:read","cases:write","research:run","artifacts:read","cases:control"]}}`
}

func TestConfigRead(t *testing.T) {
	data := t.TempDir()
	path := filepath.Join(t.TempDir(), "config.json")
	write := func(text string) {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("\xef\xbb\xbf" + configText(data))
	if _, err := LoadConfig(path); err == nil {
		t.Error("no cases folder")
	}
	cases := filepath.Join(data, "cases")
	if err := os.WriteFile(cases, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Error("cases is a file")
	}
	if err := os.Remove(cases); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cases, 0700); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	p, profile := c.Projects["project"], c.Profiles["claude"]
	if c.Data != data || c.State != `C:\state` || c.Port != 8766 || !c.Authenticator || !slices.Equal(c.Operations, []string{"excel", "browser"}) || p.Daily != 20 || p.ShareStatus ||
		profile != (ResearchProfile{true, true, 2, 30, 10}) || !c.Clients["alpha"].Continuous || c.Binding != "6d34f9b8ef099523471388246b09ab15e438cc908c343a1efee4406d621498fe" {
		t.Errorf("%+v", c)
	}
	v, err := c.Verifier()
	if err != nil || slices.Contains(v.policy.Scopes, operationScope) {
		t.Error(v, err)
	}
	if _, err = LoadConfig(path + "x"); err == nil {
		t.Error("no file")
	}
	write("{")
	if _, err = LoadConfig(path); err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Error(err)
	}
	// An approval ends with a change of owner, operations or address only.
	same := configText(`C:\x`)
	for text, ends := range map[string]bool{same: false, strings.Replace(same, `"max_reviews":2`, `"max_reviews":3`, 1): false, strings.Replace(same, `"excel",`, "", 1): true,
		strings.Replace(same, "aaaa", "aaab", 1): true, strings.Replace(same, `,"authenticator":true`, "", 1): true, strings.ReplaceAll(same, "8766", "8767"): true} {
		if x, err := parseConfig([]byte(text)); err != nil || (x.Binding != c.Binding) != ends {
			t.Error("binding", ends, err)
		}
	}
}

func TestConfigRefused(t *testing.T) {
	good := configText(`C:\data`)
	if _, err := parseConfig([]byte(good)); err != nil {
		t.Fatal(err)
	}
	profile := good[strings.Index(good, `"claude":{`)+len(`"claude":`) : strings.Index(good, `},"pc"`)]
	for _, x := range [][2]string{
		{`"schema_version":1`, `"schema_version":2`}, {`"schema_version":1,`, ``}, {`"remote_only":true`, `"remote_only":false`}, {`"remote_only":true,`, ``}, {`"remote_only":true`, `"remote_only":1`},
		{`"C:\\data"`, `"data"`}, {`"C:\\state"`, `"state"`}, {`http://127.0.0.1:8766"`, `http://127.0.0.1:8766/"`}, {`http://127.0.0.1:8766"`, `https://example.com"`}, {`"port":8766`, `"port":8767`}, {`"port":8766`, `"port":"8766"`},
		{`"port":8766,`, `"port":8766,"port":8766,`}, {`"port":8766,`, `"port":8766,"Port":8766,`}, {`"port":8766,`, `"port":8766,"trusted_proxy_header":"cf-connecting-ip",`}, {`"port":8766`, `"port":null`},
		{`"profiles":["claude"]}`, `"profiles":["other"]}`}, {`"profiles":["claude"]}`, `"profiles":[null]}`}, {`"profiles":["claude"]}`, `"profiles":["claude"],"max_jobs_per_day":0}`}, {`"profiles":["claude"]}`, `"profiles":["claude"],"max_jobs_per_day":101}`},
		{`"profiles":["claude"]}`, `"profiles":["claude"],"max_jobs_per_day":1.5}`}, {`"profiles":["claude"]}`, `"profiles":["claude"],"share_status_text":"yes"}`}, {`"profiles":["claude"]}`, `"profiles":["claude"],"max_jobs":3}`}, {`{"profiles":["claude"]}`, `{}`},
		{`"projects":{"project"`, `"projects":{"pro ject"`}, {`"projects":{`, `"projects":{"project":{"profiles":["claude"]},`}, {`"projects":{"project":{"profiles":["claude"]}}`, `"projects":[]`}, {`"projects":{"project":`, `"projects":{"another":`},
		{`"clients":{`, `"clients":{"beta":{"project":"project","enabled":true,"scopes":["pc:run"]},`}, {`"enabled":true,"redirect`, `"enabled":false,"redirect`}, {`"enabled":true,"redirect`, `"redirect`}, {`,"pc:run"]`, `]`}, {`,"pc:run"]`, `,"pc:run","admin"]`},
		{`"clients":{"alpha"`, `"clients":{"beta"`}, {`"clients":{"alpha":{"project":"project"`, `"clients":{"alpha":{"project":"missing"`},
		{`"author":{"mode":"claude-cli"}`, `"author":{"mode":"api"}`}, {`"reviewer":{"mode":"claude-cli"}`, `"reviewer":{"mode":"api"}`}, {`"author":{"mode":"claude-cli"}`, `"author":{"mode":"claude-cli","key_env":"X"}`}, {`"author":{"mode":"claude-cli"},`, ``}, {`"author":{"mode":"claude-cli"}`, `"author":{}`},
		{`"max_reviews":2`, `"max_reviews":0`}, {`"max_reviews":2`, `"max_reviews":5`}, {`"max_minutes":30`, `"max_minutes":121`}, {`"max_minutes":30`, `"max_minutes":9`}, {`"max_minutes":30,"turn_minutes":10`, `"max_minutes":0,"turn_minutes":0`}, {`"turn_minutes":10`, `"turn_minutes":0`},
		{`"max_minutes":30,"turn_minutes":10`, `"max_minutes":9`}, {`"max_reviews":2`, `"max_reviews":null`}, {`"use_saved_login":true`, `"use_saved_login":null`}, {`"authenticator":true`, `"authenticator":null`},
		{`"claude":{`, `"cla ude":{"author":{"mode":"claude-cli"},"reviewer":{"mode":"claude-cli"}},"claude":{`},
		{`"redirect_uris":["https://example.com/back"],`, ``}, {`["https://example.com/back"]`, `[]`}, {`["https://example.com/back"]`, `["https://example.com/back",null]`}, {`https://example.com/back`, `http://example.com/back`}, {`https://example.com/back`, `https:///back`},
		{`https://example.com/back`, `https://u@example.com/back`}, {`https://example.com/back`, `https://example.com/back?`}, {`https://example.com/back`, `https://example.com/back#x`}, {`https://example.com/back`, `https://%zz/`},
		{profile, `[]`}, {`"enabled":true,"author"`, `"allow_paid_api":true,"enabled":true,"author"`},
		{`"pc":{"client":"alpha"`, `"pc":{"client":"beta"`}, {`["excel","browser"]`, `[]`}, {`["excel","browser"]`, `["shell"]`}, {`"remote_approval":true`, `"remote_approval":false`}, {`"remote_approval":true,`, ``}, {`"authenticator":true`, `"authenticator":"yes"`},
		{`"local_client":"alpha"`, `"local_client":"beta"`}, {`"cases:control"]}}`, `"cases:control","pc:run"]}}`}, {`,"cases:control"]}}`, `]}}`}, {`test.invalid.auth0.com`, `example.com`}, {`"domain":"test.invalid.auth0.com",`, ``},
		{`{"schema_version"`, `[{"schema_version"`}, {`"schema_version":1`, `"schema_version":1,"x":"\ud800"`},
	} {
		if strings.Count(good, x[0]) != 1 {
			t.Fatal("not a single place", x[0])
		}
		if c, err := parseConfig([]byte(strings.Replace(good, x[0], x[1], 1))); err == nil || c != nil {
			t.Error("accepted", x[1])
		}
	}
	if _, err := parseConfig([]byte(good[:len(good)-1] + strings.Repeat(" ", maxConfig) + "}")); err == nil {
		t.Error("too large")
	}
	// What a mistake looks like to the person who made it.
	_, err := parseConfig([]byte(strings.Replace(good, `"max_reviews"`, `"max_review"`, 1)))
	if err == nil || !strings.Contains(err.Error(), `"max_review"`) {
		t.Error(err)
	}
}
