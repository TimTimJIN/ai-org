package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestReport(t *testing.T) {
	native := `{"Name":"a","Enabled":true,"Execute":"C:\\x\\a.exe","Arguments":"secret-path"}`
	off := `{"Name":"b","Enabled":false,"Execute":"python","Arguments":""}`
	script := `{"Name":"c","Enabled":true,"Execute":"C:\\x\\c.cmd","Arguments":""}`
	for _, v := range []struct {
		in        string
		clear, ok bool
	}{
		{"[" + native + "]", true, true}, {"[" + native + "," + off + "]", true, true},
		{"[" + off + "]", false, true}, {"[" + native + "," + script + "]", false, true}, {"[" + strings.Replace(off, "false", "true", 1) + "]", false, true},
		{"", false, false}, {"[]", false, false}, {"null", false, false}, {"[" + native + "] x", false, false},
		{`[{"Name":"a","Execute":"C:\\x\\a.exe"}]`, false, false}, {`[{"Enabled":true}]`, false, false},
		{strings.Repeat(" ", 1<<20) + "[" + native + "]", false, false},
	} {
		var out bytes.Buffer
		clear, err := report(strings.NewReader(v.in), &out)
		if clear != v.clear || (err == nil) != v.ok || strings.Contains(out.String(), "secret") || !v.ok && out.Len() != 0 {
			t.Errorf("%.60q: %v %v %s", v.in, clear, err, out.String())
		}
	}
}
