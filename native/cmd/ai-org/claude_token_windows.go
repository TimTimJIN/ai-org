package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// claudeToken is the long-lived token of the subscription plan. It lives outside
// the data folder, which may be synchronized. Its value is never printed.
type claudeToken struct{ path string }

type savedToken struct {
	Token string `json:"token"`
	At    string `json:"saved_at"`
}

const tokenDays, tokenWarnDays = 365, 30

// A copy cut short at a line break must not be accepted.
var tokenFormat = regexp.MustCompile("^sk-ant-oat[0-9A-Za-z_-]{60,400}$")

func userToken() (claudeToken, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return claudeToken{}, errors.New("ホームフォルダーを確認できません。")
	}
	return claudeToken{filepath.Join(home, ".ai-org", "secrets", "claude-oauth.json")}, nil
}

func (c claudeToken) read() (s savedToken, ok bool) {
	info, err := os.Lstat(c.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return s, false
	}
	b, err := os.ReadFile(c.path)
	if err != nil || json.Unmarshal(b, &s) != nil || !tokenFormat.MatchString(s.Token) {
		return savedToken{}, false
	}
	return s, true
}

// save never leaves the value in a file that others could read, not even briefly.
func (c claudeToken) save(token string, at time.Time) (err error) {
	token = strings.TrimSpace(token)
	if !tokenFormat.MatchString(token) {
		return errors.New("Claude の長期トークンの形ではありません（claude setup-token が表示した sk-ant-oat… を貼り付けてください）。")
	}
	if err = os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		return err
	}
	var nonce [8]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	b, err := json.Marshal(savedToken{token, at.Format("2006-01-02T15:04:05")})
	if err != nil {
		return err
	}
	temp := strings.TrimSuffix(c.path, ".json") + "." + hex.EncodeToString(nonce[:]) + ".tmp"
	f, err := createPrivate(temp)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(temp)
		}
	}()
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(temp, c.path) // The permissions move with the file.
}

func (c claudeToken) status(now time.Time) map[string]any {
	s, ok := c.read()
	if !ok {
		problem := ""
		if _, err := os.Lstat(c.path); !errors.Is(err, os.ErrNotExist) {
			problem = "読めません（保存し直してください）"
		}
		return map[string]any{"saved": false, "error": problem}
	}
	out := map[string]any{"saved": true, "error": "", "saved_at": s.At, "days_left": nil, "warning": ""}
	const layout = "2006-01-02T15:04:05"
	saved, err := time.Parse(layout, s.At)
	wall, _ := time.Parse(layout, now.Format(layout))
	if err == nil {
		left := tokenDays - int(math.Floor(wall.Sub(saved).Hours()/24))
		out["days_left"] = left
		if left <= tokenWarnDays {
			out["warning"] = "期限が近い（claude setup-token で作り直し、set で保存）"
		}
	}
	return out
}

func claudeTokenCommand(args []string, in *os.File, out io.Writer) error {
	// A token given as an argument would stay in the shell history. Never repeat it.
	if len(args) != 1 || args[0] != "set" && args[0] != "status" && args[0] != "clear" {
		return errors.New("autopilot claude-token set | status | clear（トークンは set の後の入力で渡します）")
	}
	c, err := userToken()
	if err != nil {
		return err
	}
	if args[0] != "status" && os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
		return errors.New("自動運転の実行の中からは、トークンを変えられません（利用者が行います）。")
	}
	var result map[string]any
	switch args[0] {
	case "set":
		value, err := readHidden(in, "claude setup-token が表示したトークンを貼り付けて Enter：")
		if err != nil {
			return err
		}
		if err = c.save(value, time.Now()); err != nil {
			return err
		}
		result = c.status(time.Now())
		result["next"] = "このトークンで Claude が応答するか、次の点検で確かめてください。"
	case "clear":
		if err = os.Remove(c.path); errors.Is(err, os.ErrNotExist) {
			return errors.New("保存されたトークンはありません。")
		} else if err != nil {
			return err
		}
		result = map[string]any{"cleared": true}
	default:
		result = c.status(time.Now())
	}
	return json.NewEncoder(out).Encode(result)
}

// readHidden reads one line. A console does not show what is typed.
func readHidden(in *os.File, prompt string) (string, error) {
	const echo = 4
	handle := syscall.Handle(in.Fd())
	var mode uint32
	if syscall.GetConsoleMode(handle, &mode) == nil {
		set := syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")
		if ok, _, err := set.Call(uintptr(handle), uintptr(mode&^echo)); ok == 0 {
			return "", err
		}
		interrupted := make(chan os.Signal, 1)
		signal.Notify(interrupted, os.Interrupt)
		done := make(chan struct{})
		go func() {
			select {
			case <-interrupted: // Do not leave the user's console silent.
				set.Call(uintptr(handle), uintptr(mode))
				os.Exit(1)
			case <-done:
			}
		}()
		defer func() {
			signal.Stop(interrupted)
			close(done)
			set.Call(uintptr(handle), uintptr(mode))
			fmt.Fprintln(os.Stderr)
		}()
		fmt.Fprint(os.Stderr, prompt)
	} else {
		fmt.Fprintln(os.Stderr, prompt+"（この端末では入力が画面に出ます）")
	}
	line, err := bufio.NewReader(io.LimitReader(in, 4096)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return line, nil
}
