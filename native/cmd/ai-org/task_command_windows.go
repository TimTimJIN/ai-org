package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// taskCommand shows how the scheduler would be registered and changes nothing.
// A person runs the command: it replaces the task of the same name.
func taskCommand(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New("autopilot task-command は登録内容を表示するだけです。登録は利用者が行います。")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	command, err := registration(self)
	if err != nil {
		return err
	}
	e := json.NewEncoder(out)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	return e.Encode(map[string]any{
		"command": command, "uses_installed_version": installedVersion(self),
		// The live tick has no entry yet, so a registered task could only fail.
		"ready": false,
		"note":  "表示だけで、登録はしていません。自動運転の本番の起動は未承認のため、まだ登録しないでください。登録すると同じ名前の今のタスクを置き換えます（ログオン中だけ・15分ごと・同時実行しない・電源接続時だけ）。",
	})
}

func registration(program string) (string, error) {
	action := syscall.EscapeArg(program) + " autopilot tick --log"
	if n := len([]rune(action)); !filepath.IsAbs(program) || strings.ContainsAny(program, "\"%\r\n") || n > 261 {
		return "", errors.New("実行ファイルの場所をタスクに登録できません。") // schtasks takes 261 characters.
	}
	words := []string{"schtasks", "/Create", "/TN", "ai-org autopilot", "/SC", "MINUTE", "/MO", "15", "/IT", "/F", "/TR", action}
	for i := range words {
		words[i] = syscall.EscapeArg(words[i])
	}
	return strings.Join(words, " "), nil
}

// installedVersion tells a deployed program from one built in a checkout.
func installedVersion(program string) bool {
	base, err := filepath.EvalSymlinks(filepath.Join(os.Getenv("LOCALAPPDATA"), "ai-org"))
	if err != nil || !filepath.IsAbs(base) {
		return false
	}
	rel, err := filepath.Rel(base, program)
	return err == nil && filepath.IsLocal(rel)
}
