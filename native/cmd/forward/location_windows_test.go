package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStableLookup(t *testing.T) {
	base := filepath.Join(t.TempDir(), "試験 base")
	root, data := filepath.Join(base, "current"), filepath.Join(base, "data")
	mkdir := func(path string) {
		t.Helper()
		if e := os.MkdirAll(path, 0700); e != nil {
			t.Fatal(e)
		}
	}
	write := func(path, stringValue string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(stringValue), 0600); e != nil {
			t.Fatal(e)
		}
	}
	mkdir(root)
	mkdir(data)
	config := filepath.Join(root, "location.json")
	pointer := filepath.Join(data, "ai-org-home.txt")
	raw, e := json.Marshal(map[string]string{"data": data, "project": base})
	if e != nil {
		t.Fatal(e)
	}
	write(config, string(raw))
	check := func(want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		e := stableLookup(root, args, &out)
		if (e == nil) != (want != "") || out.String() != want {
			t.Fatalf("args=%v output=%q error=%v", args, out.String(), e)
		}
	}
	for _, tag := range []string{"v1.2.3", "v2.0.0-rc.4"} {
		home := filepath.Join(base, tag)
		bin := filepath.Join(home, "native", "ai-org.exe")
		mkdir(filepath.Dir(bin))
		write(pointer, home+"\r\n")
		check("", "--home")
		write(bin, "fixture")
		check(home+"\n", "--home")
		check("", "--git-dir")
		hooks := filepath.Join(home, "extensions", "dev", "githooks")
		mkdir(hooks)
		check(filepath.ToSlash(hooks)+"\n", "--git-dir")
	}
	home := filepath.Join(base, "v1.2.3")
	for _, v := range []string{"", "v1.2.3", home + "\n" + home, filepath.Join(base, "other"), filepath.Join(base, "v2.0.0"), base + "\\.\\v1.2.3", home + "\x00", "\ufeff" + home} {
		write(pointer, v)
		check("", "--home")
	}
	write(pointer, home)
	for _, args := range [][]string{nil, {"finish"}, {"--home", "extra"}, {"--git-dir", "--home"}, {"git-guard", "commit"}} {
		check("", args...)
	}
	check(home+"\n", "--home")
	for _, v := range []string{"{}", "null", string(raw) + "{}", string(raw[:len(raw)-1]) + `,"data":"C:\\bad"}`, string(raw[:len(raw)-1]) + `,"other":true}`, string(bytes.Repeat([]byte(" "), 32769)) + string(raw)} {
		write(config, v)
		check("", "--home")
	}
}
