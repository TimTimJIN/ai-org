package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func defaultPath(id string) string {
	dir := os.Getenv("AI_ORG_TOKEN_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "ai-org")
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	return filepath.Join(dir, id+"-"+hex.EncodeToString(nonce[:])+".token")
}

func readToken(path string) string {
	if path == "" {
		return ""
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 256 {
		return ""
	}
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 257))
	if e != nil || len(b) > 256 {
		return ""
	}
	t := strings.TrimSpace(string(b))
	if len(t) != 64 {
		return ""
	}
	if _, e := hex.DecodeString(t); e != nil {
		return ""
	}
	return t
}

func saveToken(path, token string) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := createPrivate(path)
	if errors.Is(e, os.ErrExist) {
		return errors.New("保存先が既に存在します。上書きせず中止しました。")
	}
	if e != nil {
		return e
	}
	_, e = f.WriteString(token)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	if readToken(path) != token {
		return errors.New("トークンの保存を確認できません。")
	}
	return nil
}
