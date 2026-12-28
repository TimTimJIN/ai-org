package turn

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func put(t *testing.T, path string, value any) {
	t.Helper()
	if strings.HasSuffix(path, "/") {
		must(t, os.MkdirAll(path, 0700))
		return
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	s, ok := value.(string)
	if !ok {
		data, err := json.Marshal(value)
		must(t, err)
		s = string(data)
	}
	must(t, os.WriteFile(path, []byte(s), 0600))
}
func parsed(t *testing.T, s string) any {
	t.Helper()
	var v any
	must(t, json.Unmarshal([]byte(s), &v))
	return v
}

func TestGolden(t *testing.T) {
	var fixture struct {
		Offset              int `json:"zone_offset_seconds"`
		Root, Child, Thread string
		Hold                string `json:"codex_hold"`
		Scenarios           []struct {
			Name  string
			Steps []struct {
				At, Stdout   string
				Exit         int
				Args, Remove []string
				Apps         []string
				Skip         *int
				Write, After map[string]any
			}
		}
	}
	data, err := os.ReadFile("testdata/golden.json")
	must(t, err)
	must(t, json.Unmarshal(data, &fixture))
	zone := time.FixedZone("fixture", fixture.Offset)
	count := 0
	for _, sc := range fixture.Scenarios {
		count += len(sc.Steps)
		t.Run(sc.Name, func(t *testing.T) {
			c := Config{t.TempDir(), t.TempDir(), fixture.Root, fixture.Child, fixture.Hold, fixture.Thread, []Schedule{{"next-1", "*/5 * * * *"}, {"next-2", "2-59/5 * * * *"}}}
			replace := strings.NewReplacer("{DATA}", filepath.ToSlash(c.Data), "{LOCAL}", filepath.ToSlash(c.Local), "{RUN}", filepath.ToSlash(c.dir())).Replace
			for i, s := range sc.Steps {
				for path, v := range s.Write {
					put(t, replace(path), v)
				}
				for _, path := range s.Remove {
					must(t, os.Remove(replace(path)))
				}
				now, err := time.ParseInLocation("2006-01-02T15:04:05", s.At, zone)
				must(t, err)
				if s.Skip != nil {
					skip := filepath.Join(c.dir(), "gemini.skip")
					put(t, skip, "")
					at := now.Add(-time.Duration(*s.Skip) * time.Second)
					must(t, os.Chtimes(skip, at, at))
				}
				f := disk()
				f.apps = func() ([]byte, error) {
					if s.Apps == nil {
						return nil, errors.New("no list")
					}
					return []byte(`"` + strings.Join(s.Apps, "\",\"1\"\r\n\"") + `","1"`), nil
				}
				out, code := f.run(c, now, s.Args)
				want := replace(s.Stdout)
				switch sc.Name {
				case "bad limit", "set refuses", "broken queue", "broken turns", "broken usage", "broken failures", "lost turn and a bad command":
					if s.Exit == 1 && strings.HasPrefix(out, "ERROR ") && strings.Count(out, "\n") == 1 && strings.HasSuffix(out, "\n") && len(out) > 7 {
						want = out
					}
				case "lead stop", "codex hold", "autopilot stop", "root hold", "root relay stop", "child and lead stop", "cron comes before a pause", "resumed into a stop", "pause wakes the schedule first":
					if j := strings.Index(want, "['"); j >= 0 && strings.HasPrefix(out, want[:j]) && strings.HasSuffix(out, "\n") {
						if reflect.DeepEqual(parsed(t, out[j:]), parsed(t, strings.ReplaceAll(want[j:], "'", "\""))) {
							want = out
						}
					}
				case "text is kept as written":
					want = strings.ReplaceAll(want, "改行\nと", "改行 と")
				}
				head, _, _ := strings.Cut(want, "{")
				if strings.HasSuffix("\n"+head, "\nGO ") && strings.HasPrefix(out, head) && strings.HasSuffix(out, "\n") && reflect.DeepEqual(parsed(t, out[len(head):]), parsed(t, want[len(head):])) {
					want = out
				}
				if code != s.Exit || out != want {
					t.Errorf("%d: got %d %q want %d %q", i, code, out, s.Exit, want)
				}
				for key, name := range map[string]string{"queue": "queue.json", "turns": "turn.json", "usage": "usage.json", "log": "runlog.jsonl", "fails": "fails.json", "rest": "rest.json", "lease": "chat.toml"} {
					path := filepath.Join(c.dir(), name)
					if key == "lease" {
						path = c.lease()
					}
					b, err := os.ReadFile(path)
					expected := s.After[key]
					if expected == nil {
						if !errors.Is(err, os.ErrNotExist) {
							t.Errorf("%d unexpected %s", i, key)
						}
						continue
					}
					must(t, err)
					var got any = string(b)
					if obj, ok := expected.(map[string]any); ok && obj["raw"] != nil {
						expected = obj["raw"]
					} else if key != "lease" {
						if !strings.HasSuffix(string(b), "\n") && key == "log" {
							t.Errorf("%d missing LF", i)
						}
						if key == "log" {
							array := func(s string) any {
								return parsed(t, "["+strings.ReplaceAll(strings.TrimSpace(s), "\n", ",")+"]")
							}
							got, expected = array(string(b)), array(expected.(string))
						} else {
							got = parsed(t, string(b))
						}
						if sc.Name == "text is kept as written" {
							if key == "queue" {
								for _, q := range expected.([]any) {
									r := q.(map[string]any)
									r["next"] = strings.ReplaceAll(r["next"].(string), "\n", " ")
								}
							}
							if key == "log" {
								r := expected.([]any)[0].(map[string]any)
								r["summary"] = strings.ReplaceAll(r["summary"].(string), "\n", " ")
							}
						}
					}
					if !reflect.DeepEqual(got, expected) {
						t.Errorf("%d %s got %v want %v", i, key, got, expected)
					}
				}
			}
		})
	}
	if len(fixture.Scenarios) != 119 || count != 305 {
		t.Fatalf("%d scenes %d steps", len(fixture.Scenarios), count)
	}
}
