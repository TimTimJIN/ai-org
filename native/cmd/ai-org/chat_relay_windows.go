package main

import (
	"ai-org/native/extensions/desktop"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// chatRelayCommand opens the relay window on the folder that the earlier
// Python window uses, so both share one lock and one stop request.
func chatRelayCommand(args []string, open func(string) error) error {
	if len(args) != 0 {
		return errors.New("chat-relay に追加の引数は不要です。")
	}
	if own := strings.TrimSpace(os.Getenv("CHAT_RELAY_DATA")); own != "" {
		if !filepath.IsAbs(own) {
			return errors.New("CHAT_RELAY_DATA には絶対パスを指定してください。")
		}
		return open(own)
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	root := filepath.Dir(cases)
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return errors.New("データフォルダーが見つかりません。設定を確認してください。")
	}
	return open(filepath.Join(root, "data"))
}

func openChatRelay(args []string) error { return chatRelayCommand(args, desktop.RunChatRelay) }
