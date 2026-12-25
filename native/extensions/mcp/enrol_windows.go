package mcp

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed enrol.html
var enrolPage string

var enrolTemplate = template.Must(template.New("enrol").Parse(enrolPage))

const (
	enrolTime     = 10 * time.Minute
	enrolFailures = 5
)

// ErrEnrolled: a new authenticator needs the old one removed by the owner first.
var ErrEnrolled = errors.New("認証アプリは登録済みです。登録し直す前に、本人がこのPCで今の登録を削除してください。")

// enrolling is one try to register the authenticator, on a page of this PC that
// only the browser started for it knows. The seed exists only in this process
// and on that page, until the first right code stores it encrypted.
type enrolling struct {
	path, file, host, page string
	binding                string
	seed                   []byte
	until                  time.Time
	now                    func() time.Time

	mu       sync.Mutex
	failures int
	err      error
	end      chan struct{}
}

// Enrol opens the page and waits until it is used or the time is up. Never
// offer it as an MCP tool. It cannot keep out a program that already runs as the
// same Windows user: that one can read whatever the user can.
func Enrol(ctx context.Context, config string, open func(url string) error) error {
	s, err := openApprovals(config)
	if err != nil {
		return err
	}
	if !s.Config.Authenticator {
		return errors.New("この設定では認証アプリを使いません。")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	e, err := s.enrolling(l.Addr().String())
	if err != nil {
		return err
	}
	server := &http.Server{Handler: e, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() { _ = server.Serve(l) }()
	defer server.Close()
	if err = open("http://" + e.host + e.path); err != nil {
		return errors.New("ブラウザーを開けませんでした。何も登録していません。")
	}
	select {
	case <-ctx.Done():
		return errors.New("中止しました。何も登録していません。")
	case <-time.After(time.Until(e.until)):
		return errors.New("時間切れです。何も登録していません。")
	case <-e.end:
	}
	// The last page is still on its way.
	last, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = server.Shutdown(last)
	return e.err
}

func (s Approvals) enrolling(host string) (*enrolling, error) {
	e := &enrolling{file: filepath.Join(s.Config.State, factorSeed), host: host, binding: s.Config.Binding, now: time.Now, end: make(chan struct{})}
	if _, err := os.Lstat(e.file); err == nil {
		return nil, ErrEnrolled
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	e.until = e.now().Add(enrolTime)
	e.seed = make([]byte, 20)
	rand.Read(e.seed)
	var path [16]byte
	rand.Read(path[:])
	e.path = "/" + hex.EncodeToString(path[:])
	q, err := newQR(enrolURI(e.seed))
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for row := range qrSize {
		for col := range qrSize {
			if q.dark[row][col] {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", col+4, row+4)
			}
		}
	}
	e.page = b.String()
	return e, nil
}

func enrolURI(seed []byte) string {
	return "otpauth://totp/ai-org%20Remote:default?secret=" + base32.StdEncoding.EncodeToString(seed) + "&issuer=ai-org%20Remote&algorithm=SHA1&digits=6&period=30"
}

type enrolView struct {
	Nonce, Path, Over, Until string
	Done                     bool
	Left                     int
}

func (e *enrolling) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var nonce [16]byte
	rand.Read(nonce[:])
	v := enrolView{Nonce: hex.EncodeToString(nonce[:]), Path: e.page, Until: e.until.Format("15:04")}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+v.Nonce+"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.Host != e.host || r.URL.EscapedPath() != e.path || r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case <-e.end: // It is decided, and the seed must not be shown again.
		w.WriteHeader(http.StatusGone)
		return
	default:
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		// Another page may send a form here, but not know the path or this origin.
		if r.Header.Get("Origin") != "http://"+e.host {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if r.ParseForm() != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		e.submit(r.PostForm.Get("otp"), &v)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	_ = enrolTemplate.Execute(w, v)
}

func (e *enrolling) submit(digits string, v *enrolView) {
	finish := func(text string) {
		if v.Over = text; text != "" {
			e.err = errors.New(text + "何も登録していません。")
		}
		v.Done = text == ""
		close(e.end)
	}
	now := e.now()
	if !now.Before(e.until) {
		finish("時間切れです。")
		return
	}
	step := matchOTP(e.seed, digits, now)
	if step < 0 {
		if e.failures++; e.failures >= enrolFailures {
			finish("6桁が5回続けて違いました。")
		} else {
			v.Left = enrolFailures - e.failures
		}
		return
	}
	if err := e.store(step); err != nil {
		finish("登録を保存できませんでした。")
		return
	}
	finish("")
}

// store keeps the step too, so that the digits just typed approve nothing.
func (e *enrolling) store(step int64) error {
	raw, err := protect([]byte(encode(enrolment{e.binding, base32.StdEncoding.EncodeToString(e.seed), step})))
	if err != nil {
		return err
	}
	f, err := os.OpenFile(e.file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return errors.Join(err, os.Remove(e.file))
	}
	return nil
}
