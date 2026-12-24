// Opt-in Windows integration check. Use only a disposable profile and a
// generated test page, with no connection to the user's browser session.
package main

import (
	"ai-org/native/extensions/autopilot"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func systemDPI(t *testing.T) uintptr {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := syscall.NewLazyDLL("user32.dll")
	set := user.NewProc("SetThreadDpiAwarenessContext")
	old, _, _ := set.Call(^uintptr(1))
	if old == 0 {
		t.Fatal("system DPI context")
	}
	defer set.Call(old)
	dpi, _, _ := user.NewProc("GetDpiForSystem").Call()
	if dpi == 0 {
		t.Fatal("system DPI unavailable")
	}
	return dpi
}

func TestDashboardBrowser(t *testing.T) {
	driver, browser := os.Getenv("PHASE_TEST_DRIVER"), os.Getenv("PHASE_TEST_CHROME")
	if driver == "" && browser == "" {
		t.Skip("requires local Chrome and matching ChromeDriver")
	}
	if !filepath.IsAbs(driver) || !filepath.IsAbs(browser) {
		t.Fatal("absolute paths required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, driver, "--port=0")
	cmd.Dir = t.TempDir()
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	scan := bufio.NewScanner(stdout)
	port := regexp.MustCompile("started successfully on port ([0-9]+)")
	var endpoint string
	for scan.Scan() {
		if p := port.FindStringSubmatch(scan.Text()); len(p) == 2 {
			endpoint = "http://127.0.0.1:" + p[1] + "/session"
			break
		}
	}
	if endpoint == "" {
		t.Fatal("no local driver")
	}
	client := http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	post := func(path string, data any) json.RawMessage {
		t.Helper()
		b, e := json.Marshal(data)
		if e != nil {
			t.Fatal(e)
		}
		res, e := client.Post(endpoint+path, "application/json", bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		var v struct{ Value json.RawMessage }
		if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&v) != nil {
			t.Fatalf("driver %s returned %d", path, res.StatusCode)
		}
		return v.Value
	}
	args := []string{"--headless=new", "--user-data-dir=" + t.TempDir(), "--no-first-run", "--disable-sync", "--disable-background-networking", "--disable-extensions", "--host-resolver-rules=MAP * ~NOTFOUND", "--remote-debugging-pipe"}
	nativeScale := os.Getenv("PHASE_TEST_SYSTEM_SCALE") == "1"
	if nativeScale {
		// Headless Chrome defaults to scale 1 even on high-DPI Windows.
		// Opt in to a disposable offscreen regular window for system scaling.
		args = append(args[1:], "--window-position=-25000,0", "--window-size=980,800", "--no-default-browser-check", "--disable-component-update")
	}
	options := map[string]any{"binary": browser, "args": args}
	var session struct{ SessionID string }
	raw := post("", map[string]any{"capabilities": map[string]any{"alwaysMatch": map[string]any{"goog:chromeOptions": options}}})
	if json.Unmarshal(raw, &session) != nil || session.SessionID == "" {
		t.Fatal("no session")
	}
	endpoint += "/" + session.SessionID
	defer func() {
		req, _ := http.NewRequest("DELETE", endpoint, nil)
		res, e := client.Do(req)
		if e != nil {
			t.Error(e)
			return
		}
		res.Body.Close()
	}()
	cdp := func(method string, params map[string]any) json.RawMessage {
		return post("/goog/cdp/execute", map[string]any{"cmd": method, "params": params})
	}
	js := func(expr string) string {
		return string(post("/execute/sync", map[string]any{"script": "return " + expr, "args": []string{}}))
	}
	key := func(s string) {
		post("/actions", map[string]any{"actions": []any{map[string]any{"type": "key", "id": "keyboard", "actions": []any{map[string]string{"type": "keyDown", "value": s}, map[string]string{"type": "keyUp", "value": s}}}}})
	}
	for _, monitor := range []string{"healthy", "paused"} {
		r := report{Monitor: monitor, Evidence: map[string]audit{}, Runs: autopilot.Metrics{Failed: 1, Open: 1}, Release: release{InstalledTag: "v1.0.0", Tracking: delta{Ahead: 7}}}
		for id := range names {
			r.Evidence[id] = audit{Stage: "review"}
		}
		r.selectNext("")
		var b bytes.Buffer
		if e := dashboard(&b, r); e != nil {
			t.Fatal(e)
		}
		post("/url", map[string]any{"url": "data:text/html;charset=utf-8;base64," + base64.StdEncoding.EncodeToString(b.Bytes())})
		if nativeScale {
			cdp("Emulation.clearDeviceMetricsOverride", map[string]any{})
			dpi := systemDPI(t)
			scale := float64(dpi) / 96
			for _, target := range []int{980, 640} {
				post("/window/rect", map[string]any{"x": -25000, "y": 0, "width": target, "height": 800})
				t.Log("system DPI", dpi, "browser scale", js("devicePixelRatio"), "width", js("innerWidth"))
				if js(fmt.Sprintf("devicePixelRatio===%g && innerWidth>=320 && Math.abs(innerWidth-%d)<40 && document.documentElement.scrollWidth<=innerWidth && document.querySelectorAll('li').length===20 && [...document.querySelectorAll('main *')].every(e=>e.getBoundingClientRect().right<=innerWidth+1)", scale, target)) != "true" {
					t.Fatal("unmodified browser scale or layout mismatch", monitor)
				}
			}
		}
		// CSS zoom is a reflow stress test, not OS scaling or a screen reader.
		for _, zoom := range []float64{1, 1.25, 1.5, 2} {
			js(fmt.Sprintf("(document.body.style.zoom='%g')", zoom))
			for _, width := range []int{1280, 880, 640, 320} {
				if float64(width)/zoom < 320 {
					continue
				}
				cdp("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": 800, "deviceScaleFactor": 1, "mobile": false})
				if js(fmt.Sprintf("innerWidth===%d && document.documentElement.scrollWidth<=innerWidth && document.querySelectorAll('li').length===20 && [...document.querySelectorAll('main *')].every(e=>e.getBoundingClientRect().right<=innerWidth+1)", width)) != "true" {
					t.Fatal("layout", monitor, width, zoom)
				}
				if js(`(() => {
					const f = document.querySelector("footer");
					f.scrollIntoView({block:"end"});
					const rect = f.getBoundingClientRect();
					return rect.height > 0 && rect.top >= -1 && rect.bottom <= innerHeight + 1 &&
						f.scrollHeight <= f.clientHeight + 1 && f.innerText.includes("判断できない場合");
				})()`) != "true" {
					t.Fatal("approval guidance clipped", monitor, width, zoom)
				}
			}
		}
		js("document.body.style.zoom='1'")
		if nativeScale {
			cdp("Emulation.clearDeviceMetricsOverride", map[string]any{})
			if js(fmt.Sprintf("devicePixelRatio===%g", float64(systemDPI(t))/96)) != "true" {
				t.Fatal("system scale was not restored")
			}
		}
		accessible := func() string {
			raw := cdp("Accessibility.getFullAXTree", map[string]any{})
			var tree struct {
				Nodes []struct {
					Ignored bool
					Name    struct{ Value string }
				}
			}
			if json.Unmarshal(raw, &tree) != nil {
				t.Fatal("accessibility tree")
			}
			var labels []string
			for _, n := range tree.Nodes {
				if !n.Ignored {
					labels = append(labels, n.Name.Value)
				}
			}
			return strings.Join(labels, "\n")
		}
		tree := accessible()
		want := "監視正常"
		if monitor == "paused" {
			want = "監視停止中"
		}
		for _, label := range []string{want, "優先改善の進捗", "案件ごとの状況", "終了記録", "未送信 7 件"} {
			if !strings.Contains(tree, label) {
				t.Fatal("missing accessible text", label)
			}
		}
		key("\ue004")
		if js("document.activeElement.matches('summary:focus-visible')") != "true" {
			t.Fatal("focus")
		}
		for _, expected := range []string{"false", "true"} {
			key("\ue007")
			if js("document.querySelector('details').open") != expected {
				t.Fatal("keyboard disclosure")
			}
			if strings.Contains(accessible(), names["P1-85"]) != (expected == "true") {
				t.Fatal("accessibility disclosure")
			}
		}
	}
}
