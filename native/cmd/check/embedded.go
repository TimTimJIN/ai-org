package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Git status normalizes line endings. go:embed copies the actual bytes.
func checkEmbeddedCheckout() {
	base, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	list := run("", "", 0, "go", "list", "-deps", "-f", "{{if and .Module .Module.Main .EmbedFiles}}{{range .EmbedFiles}}{{$.Dir}}/{{.}}{{\"\\n\"}}{{end}}{{end}}", "./cmd/ai-org")
	count := 0
	for _, name := range strings.Split(list, "\n") {
		name = strings.TrimSuffix(name, "\r")
		if name == "" {
			continue
		}
		rel, err := filepath.Rel(base, filepath.Clean(name))
		if err != nil || !filepath.IsLocal(rel) {
			panic("unexpected embed path")
		}
		path := "native/" + filepath.ToSlash(rel)
		expected := run("..", "", 0, "git", "cat-file", "--filters", "HEAD:"+path)
		if strings.HasSuffix(path, ".ps1") && strings.Contains(strings.ReplaceAll(expected, "\r\n", ""), "\n") {
			panic("PowerShell 配布用の改行規則を確認してください " + path)
		}
		if reason := embeddedDifference(read(rel), []byte(expected)); reason != "" {
			panic(fmt.Sprintf("埋め込みファイルが配布時と異なります（%s） %s", reason, path))
		}
		count++
	}
	if count == 0 {
		panic("no embedded files found")
	}
	fmt.Println("Embedded checkout verified", count)
}

func embeddedDifference(actual, expected []byte) string {
	if bytes.Equal(actual, expected) {
		return ""
	}
	lf := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	if bytes.Equal(lf(actual), lf(expected)) {
		return "改行形式"
	}
	return "内容"
}
