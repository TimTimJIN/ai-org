package main

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestPackage(t *testing.T) {
	b := []byte("synthetic build")
	a, e := pack(b)
	if e != nil {
		t.Fatal(e)
	}
	second, e := pack(b)
	if e != nil || !bytes.Equal(a, second) {
		t.Fatal("unstable archive")
	}
	got, e := checkedBinary(a, digest(b))
	if e != nil || !bytes.Equal(got, b) {
		t.Fatal(e)
	}
	if _, e = checkedBinary(a, digest([]byte("other"))); e == nil {
		t.Fatal("incorrect digest")
	}
	if _, e = checkedBinary(a[:len(a)/2], digest(b)); e == nil {
		t.Fatal("truncated archive")
	}
}
func TestPackageRejectUnexpectedEntries(t *testing.T) {
	b := []byte("synthetic build")
	for _, name := range []string{"../" + binary, binary, "data.sqlite3"} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for _, k := range []string{binary, name, "SHA256SUMS"} {
			w, e := z.Create(k)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(b); e != nil {
				t.Fatal(e)
			}
		}
		if e := z.Close(); e != nil {
			t.Fatal(e)
		}
		if _, e := checkedBinary(buf.Bytes(), digest(b)); e == nil {
			t.Fatal(name)
		}
	}
}
