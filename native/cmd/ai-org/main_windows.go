// Windows session commands. No fallback to the current directory for data.
package main

import (
	"ai-org/native/extensions/desktop"
	"ai-org/native/extensions/dev"
	"ai-org/native/extensions/relay"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "[ai-org] 中止：", err)
		if errors.Is(err, errArguments) || (len(os.Args) > 2 && os.Args[1] == "dev" && os.Args[2] == "claude-guard") {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func dataRoot() (string, error) {
	root := strings.TrimSpace(os.Getenv("AI_ORG_DATA"))
	if root == "" {
		path := os.Getenv("AI_ORG_CONFIG")
		if path == "" {
			home, e := os.UserHomeDir()
			if e != nil {
				return "", e
			}
			path = filepath.Join(home, ".ai-org", "config.json")
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return "", e
		}
		var config struct {
			Data string `json:"data"`
		}
		if e = json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &config); e != nil {
			return "", e
		}
		root = strings.TrimSpace(config.Data)
	}
	if !filepath.IsAbs(root) {
		return "", errors.New("データフォルダーには絶対パスを指定してください。")
	}
	return filepath.Join(root, "cases"), nil
}

func current(store *casestore.Store) bool {
	_, f, e := store.OpenSource("STATUS.md")
	if e != nil {
		return false
	}
	defer f.Close()
	today := time.Now().Format("2006-01-02")
	re := regexp.MustCompile("^更新[：:]\\s*" + today)
	lines := bufio.NewScanner(f)
	for i := 0; i < 10 && lines.Scan(); i++ {
		if re.MatchString(strings.TrimPrefix(lines.Text(), "\ufeff")) {
			return true
		}
	}
	return false
}

func run(args []string, out io.Writer) error {
	if usage, ok := commandHelp(args); ok {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if mixedHelp(args) {
		return errArguments
	}
	return dispatch(args, out, func(c catalog.Catalog) error { return desktop.Run(c, progressOverview(c.Cases)) })
}

func dispatch(args []string, out io.Writer, openDesktop func(catalog.Catalog) error) error {
	if len(args) == 0 {
		return errArguments
	}
	cmd := args[0]
	switch cmd {
	case "desktop":
		if len(args) != 1 {
			return errors.New("desktop に追加の引数は不要です。")
		}
		root, err := dataRoot()
		if err != nil {
			return err
		}
		return openDesktop(catalog.Catalog{Cases: root})
	case "chat-relay":
		return openChatRelay(args[1:])
	case "autopilot":
		return autopilotCommand(args[1:], out)
	case "relay":
		if len(args) > 1 && args[1] == "research" {
			return researchCommand(args[2:], out)
		}
		if len(args) > 1 && (args[1] == "stop" || args[1] == "clear-stop") {
			return relayStopCommand(args[1:], out)
		}
		if len(args) > 1 && args[1] == "run" {
			return relayRun(args[1:], out)
		}
		return relay.Command(args[1:], os.Stdin, out)
	case "mcp":
		return mcpCommand(args[1:], os.Stdin, out)
	case "dev":
		return (dev.Runtime{ReadToken: readToken, Finish: finish}).Run(args[1:], os.Stdin, out)
	case "snapshot", "review-note", "recover", "work-state", "confirm-direction", "history":
		return auditCommand(args, out)
	case "knowledge":
		return knowledgeCommand(args[1:], out)
	case "report":
		return reportCommand(args, out)
	case "progress":
		return progressCommand(args, out)
	case "attention":
		return attentionCommand(args, out)
	case "allocate":
		return allocateCommand(args, out)
	case "batch":
		return batchCommand(args, out)
	case "preview":
		return previewCommand(args, out)
	case "intake":
		return intakeCommand(args, out)
	case "template":
		return templateCommand(args, out)
	case "acceptance":
		return acceptanceCommand(args, out)
	case "create", "queue-draft", "draft-status", "confirm-draft", "search", "details", "comment", "acknowledge", "handoff":
		return casesCommand(args, out)
	}
	return sessionCommand(args, out)
}

func sessionCommand(args []string, out io.Writer) error {
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.String("case", "", "")
	file := fs.String("token-file", "", "")
	var agent string
	var asJSON, unchanged, turn bool
	switch cmd {
	case "start":
		fs.StringVar(&agent, "agent", "", "")
	case "status":
		fs.BoolVar(&asJSON, "json", false, "")
	case "finish":
		fs.BoolVar(&unchanged, "status-unchanged", false, "")
		fs.BoolVar(&turn, "turn-done", false, "")
	case "guard", "pause-ack":
	default:
		return errArguments
	}
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *id == "" || (cmd == "start" && strings.TrimSpace(agent) == "") {
		return errArguments
	}
	root, e := dataRoot()
	if e != nil {
		return e
	}
	store, e := casestore.Open(root, *id)
	if e != nil {
		return e
	}
	defer store.Close()
	m := editing.New(store)
	path := *file
	if path == "" {
		path = os.Getenv("AI_ORG_TOKEN_FILE")
	}
	token := readToken(path)
	if cmd == "guard" {
		return m.WithWrite(token, func() error { fmt.Fprintln(out, "[ai-org] 編集権を確認しました。"); return nil })
	}
	look := m.Status
	if cmd == "status" {
		look = m.ReadOnlyStatus // Read-only: also works where the gate cannot be written.
	}
	s, e := look(token)
	if e != nil {
		return e
	}
	if path != "" {
		s.TokenFile = &path
	}
	switch cmd {
	case "status":
		return displayStatus(out, s, asJSON)
	case "start":
		if s.State != "active" {
			return errors.New("案件は停止中です。")
		}
		if s.Owner == nil {
			path = *file
			if path == "" {
				path = defaultPath(*id)
			}
			token, e = m.AcquireSaved(agent, func(t string) error { return saveToken(path, t) })
			if e != nil {
				return fmt.Errorf("取得を確認できません。保存先 %s を確認してください：%w", path, e)
			}
			fmt.Fprintln(out, "[ai-org] 編集権を取得しました。")
		} else if !s.Mine {
			return errors.New("別の会話が編集権を保持しています。")
		} else {
			fmt.Fprintln(out, "[ai-org] この会話はすでに編集権を持っています。")
		}
		fmt.Fprintln(out, "トークンファイル："+path)
		s, e = m.Status(token)
		if e != nil {
			return e
		}
		if s.Mine && s.State == "paused" && s.Phase == "pending" {
			return errors.New("編集権を保持したまま停止要求を受けました。編集せず、同じトークンファイルで status を確認し、停止要求中なら pause-ack で停止を報告してください。")
		}
		if !s.Mine || s.State != "active" {
			return errors.New("編集権または停止状態が変わりました。")
		}
		if s.Needs {
			if s.RequestID == nil {
				return errors.New("再開要求IDがありません。")
			}
			if _, e = m.ConfirmDirection(token, *s.RequestID); e != nil {
				return e
			}
			fmt.Fprintln(out, "[ai-org] 方針の確認を記録しました。")
		}
		fmt.Fprintln(out, s.Turn)
		fmt.Fprintln(out, "方針（direction）："+s.Direction)
		return nil
	}
	if !s.Mine {
		return errors.New("この会話は編集権を持っていません。")
	}
	if cmd == "pause-ack" {
		if s.Phase != "pending" || s.RequestID == nil {
			return errors.New("報告が必要な停止要求はありません。")
		}
		if _, e = m.AcknowledgePause(token, *s.RequestID); e != nil {
			return e
		}
		fmt.Fprintln(out, "[ai-org] 停止を報告しました。")
		return nil
	}
	return finish(store, m, path, token, unchanged, turn, out)
}
func finish(store *casestore.Store, m *editing.Manager, path, token string, unchanged, turn bool, out io.Writer) error {
	var e error
	if !unchanged && !current(store) {
		return errors.New("案件の STATUS.md 冒頭の更新日を確認してください。")
	}
	if turn {
		note, err := m.ReleaseTurn(token)
		if err != nil {
			return err
		}
		if note != "" {
			fmt.Fprintln(out, note)
		}
	} else if e = m.Release(token); e != nil {
		return e
	}
	if readToken(path) != token {
		return errors.New("編集権を返しました。保存先が変わったため削除していません。")
	}
	if e = os.Remove(path); e != nil {
		return fmt.Errorf("編集権を返しましたがトークンを削除できません：%w", e)
	}
	fmt.Fprintln(out, "[ai-org] 編集権を返し、トークンファイルを消しました。")
	return nil
}

func writeSessionStatus(out io.Writer, s editing.Status) error {
	owner := "なし"
	if s.Owner != nil {
		owner = *s.Owner + "（" + *s.Since + "）"
	}
	valid := "未指定"
	if s.TokenFile != nil {
		valid = "無効"
	}
	if s.Mine {
		valid = "有効"
	}
	fmt.Fprintf(out, "案件：%s　状態：%s（phase=%s）\n", s.Case, s.State, s.Phase)
	if s.State == "paused" && s.RequestID != nil {
		fmt.Fprintln(out, "停止要求ID："+*s.RequestID)
	}
	// Match the Python CLI's text spelling without changing the JSON boolean.
	needs := "False"
	if s.Needs {
		needs = "True"
	}
	fmt.Fprintf(out, "方針（direction）：%s\n方針確認が必要：%s\n編集権の保持者：%s\nこの会話のトークン：%s\n", s.Direction, needs, owner, valid)
	return nil
}

func displayStatus(out io.Writer, s editing.Status, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(out).Encode(s)
	}
	return writeSessionStatus(out, s)
}
