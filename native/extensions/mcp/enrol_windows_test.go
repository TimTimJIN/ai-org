package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestQR(t *testing.T) {
	// The known example of the standard: version 1, correction M.
	data := []byte{0x10, 0x20, 0x0C, 0x56, 0x61, 0x80, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11}
	if got := qrCorrection(data, 10); string(got) != "\xA5\x24\xD4\xC1\xED\x36\xC7\x87\x2C\x55" {
		t.Errorf("%x", got)
	}
	for _, text := range []string{"", strings.Repeat("a", qrBytes+1)} {
		if _, err := newQR(text); err == nil {
			t.Error("length", len(text))
		}
	}
	if n := len(enrolURI(make([]byte, 20))); n > qrBytes {
		t.Error("the link does not fit", n)
	}
	q, err := newQR(strings.Repeat("a", qrBytes))
	if err != nil {
		t.Fatal(err)
	}
	free, squares := 0, ""
	for row := range qrSize {
		for col := range qrSize {
			if !q.fixed[row][col] {
				free++
			}
			squares += map[bool]string{false: "0", true: "1"}[q.dark[row][col]]
		}
	}
	if free != 242*8 {
		t.Error("squares for data", free)
	}
	// The same text drawn by another, widely used library (segno 1.6.6).
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(squares))); got != "7c7d8f0c4003e73da15f7251163e9e8c70d31df5c29093e740bb8fe4818a6082" {
		t.Error("the drawing changed", got)
	}
}

func (f remoteFixture) enrolling() *enrolling {
	f.t.Helper()
	path, _ := f.written()
	s, err := openApprovals(path)
	if err == nil {
		err = os.Remove(filepath.Join(s.Config.State, factorSeed))
	}
	if err != nil {
		f.t.Fatal(err)
	}
	e, err := s.enrolling("127.0.0.1:9")
	if err != nil {
		f.t.Fatal(err)
	}
	return e
}

func (e *enrolling) visit(method, otp string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+e.host+e.path, strings.NewReader(url.Values{"otp": {otp}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://"+e.host)
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	return w
}

func (e *enrolling) digits() string { return otp(e.seed, e.now().Unix()/otpStep) }

func TestEnrol(t *testing.T) {
	f := newRemote(t)
	e := f.enrolling()
	page := e.visit("GET", "", nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "<path d=\"M4 4h1v1h-1z") || strings.Contains(page.Body.String(), "secret=") || page.Header().Get("Cache-Control") != "no-store" {
		t.Error(page.Code, page.Header())
	}
	q, err := newQR(enrolURI(e.seed))
	if err != nil {
		t.Fatal(err)
	}
	dark := 0
	for _, row := range q.dark {
		for _, square := range row {
			if square {
				dark++
			}
		}
	}
	if strings.Count(e.page, "h1v1h-1z") != dark {
		t.Error("the page shows another code")
	}
	nonce := regexp.MustCompile(`<style nonce="([0-9a-f]{32})">`).FindStringSubmatch(page.Body.String())
	if nonce == nil || !strings.Contains(page.Header().Get("Content-Security-Policy"), "'nonce-"+nonce[1]+"'") {
		t.Error("the page has no style")
	}
	for why, x := range map[string]struct {
		method string
		change func(*http.Request)
		status int
	}{
		"other page": {"POST", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		"no page":    {"POST", func(r *http.Request) { r.Header.Del("Origin") }, 403},
		"other host": {"POST", func(r *http.Request) { r.Host = "evil.example" }, 404},
		"other path": {"POST", func(r *http.Request) { r.URL.Path = "/" }, 404},
		"query":      {"POST", func(r *http.Request) { r.URL.RawQuery = "otp=" + e.digits() }, 404},
		"put":        {"PUT", nil, 405},
		"large":      {"POST", func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader("otp=" + strings.Repeat("1", 2000))) }, 400},
	} {
		if w := e.visit(x.method, e.digits(), x.change); w.Code != x.status || w.Body.Len() != 0 {
			t.Error(why, w.Code)
		}
	}
	if w := e.visit("POST", "12345", nil); !strings.Contains(w.Body.String(), "残り4回") {
		t.Error(w.Body)
	}
	if _, err := os.Lstat(e.file); err == nil {
		t.Fatal("stored without a code")
	}
	digits := e.digits()
	if w := e.visit("POST", digits, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "登録が完了しました") || strings.Contains(w.Body.String(), "<svg") {
		t.Error(w.Body)
	}
	<-e.end
	if e.err != nil {
		t.Error(e.err)
	}
	if w := e.visit("GET", "", nil); w.Code != 410 || w.Body.Len() != 0 {
		t.Error("shown again", w.Code)
	}
	raw, err := readProtected(e.file)
	var got enrolment
	if err != nil || json.Unmarshal(raw, &got) != nil || got.Binding != e.binding || matchOTP(e.seed, digits, e.now()) > got.Step {
		t.Error(got.Binding, err)
	}
	// The card takes the next digits of this enrolment, not the ones just used.
	f.seed, f.Config.Binding = e.seed, e.binding
	text := f.show(f.ask)
	f.at = time.Unix(got.Step*otpStep, 0)
	if r := f.card.Submit(context.Background(), f.owner, f.seal(f.proof(text))); r.Status != "denied" {
		t.Error("used twice", r)
	}
	f.at = time.Unix((got.Step+1)*otpStep, 0)
	if r := f.card.Submit(context.Background(), f.owner, f.seal(f.proof(text))); r.Status != "queued" {
		t.Error(r)
	}
}

func TestEnrolEnds(t *testing.T) {
	f := newRemote(t)
	e := f.enrolling()
	for range enrolFailures {
		e.visit("POST", "x", nil)
	}
	if w := e.visit("POST", e.digits(), nil); w.Code != 410 || e.err == nil {
		t.Error("a sixth try", w.Code)
	}
	e.end, e.err, e.failures = make(chan struct{}), nil, 0
	now := e.until
	e.now = func() time.Time { return now }
	if w := e.visit("POST", e.digits(), nil); !strings.Contains(w.Body.String(), "時間切れ") || !strings.Contains(w.Body.String(), "何も登録していません") || e.err == nil {
		t.Error(w.Body)
	}
	e.end, e.err = make(chan struct{}), nil
	e.now = time.Now
	if err := os.WriteFile(e.file, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := e.visit("POST", e.digits(), nil); !strings.Contains(w.Body.String(), "保存できませんでした") || e.err == nil {
		t.Error(w.Body)
	}
	if raw, err := os.ReadFile(e.file); err != nil || string(raw) != "other" {
		t.Error("replaced another enrolment", err)
	}
}

func TestEnrolWhole(t *testing.T) {
	f := newRemote(t)
	path, _ := f.written()
	never := func(string) error { t.Error("opened"); return nil }
	if err := Enrol(context.Background(), path, never); err != ErrEnrolled {
		t.Error(err)
	}
	file := filepath.Join(filepath.Dir(f.Queue.Service.DB.Path), factorSeed)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := Enrol(context.Background(), path, func(string) error { return ErrStorage }); err == nil {
		t.Error("no browser")
	}
	ctx, stop := context.WithCancel(context.Background())
	address := ""
	err := Enrol(ctx, path, func(u string) error {
		address = u
		r, err := http.Get(u)
		if err == nil {
			err = r.Body.Close()
			if r.StatusCode != 200 {
				t.Error(r.StatusCode)
			}
		}
		stop()
		return err
	})
	if err == nil || !strings.HasPrefix(address, "http://127.0.0.1:") {
		t.Error(address, err)
	}
	if _, err = http.Get(address); err == nil {
		t.Error("still open")
	}
	raw, err := os.ReadFile(path)
	if err = errors.Join(err, os.WriteFile(path, []byte(strings.Replace(string(raw), `"authenticator":true`, `"authenticator":false`, 1)), 0600)); err != nil {
		t.Fatal(err)
	}
	if err = Enrol(context.Background(), path, never); err == nil {
		t.Error("not in use")
	}
	if _, err = os.Lstat(file); err == nil {
		t.Error("stored")
	}
}
