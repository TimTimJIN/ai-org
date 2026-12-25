package autopilot

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseIssuer(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.StdEncoding.EncodeToString
	record := func(key string) string {
		return `{"version":1,"algorithm":"ed25519","key":"` + key + `"}`
	}
	good := record(enc(pub))
	for _, raw := range []string{good, " " + good + "\n", `{"key":"` + enc(pub) + `","algorithm":"ed25519","version":1}`, strings.Replace(good, "key", `k\u0065y`, 1), good + strings.Repeat(" ", 1024-len(good))} {
		in := []byte(raw)
		key, ok := ParseIssuer(in)
		if !ok || !bytes.Equal(key, pub) {
			t.Fatal("valid record rejected")
		}
		clear(in)
		if !bytes.Equal(key, pub) {
			t.Fatal("alias")
		}
	}
	// Flip only the unused low bits of the final symbol.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	bits := []byte(enc(pub))
	bits[42] = alphabet[strings.IndexByte(alphabet, bits[42])|1]
	if string(bits) == enc(pub) {
		t.Fatal("fixture")
	}
	bad := map[string]string{
		"empty": "", "null": "null", "array": "[" + good + "]", "trailing": good + "{}", "truncated": good[:len(good)-1],
		"large": good + strings.Repeat(" ", 1025-len(good)), "utf8": strings.Replace(good, "ed25519", "ed25519\xff", 1),
		"duplicate": strings.Replace(good, "{", `{"version":1,`, 1), "escaped duplicate": strings.Replace(good, "{", `{"v\u0065rsion":1,`, 1),
		"unknown": strings.Replace(good, "{", `{"private":"x",`, 1), "case": strings.Replace(good, "key", "Key", 1),
		"missing version": strings.Replace(good, `"version":1,`, "", 1), "missing algorithm": strings.Replace(good, `"algorithm":"ed25519",`, "", 1), "missing key": `{"version":1,"algorithm":"ed25519"}`,
		"version 2": strings.Replace(good, ":1,", ":2,", 1), "version text": strings.Replace(good, ":1,", `:"1",`, 1), "version float": strings.Replace(good, ":1,", ":1.0,", 1), "version null": strings.Replace(good, ":1,", ":null,", 1), "version nested": strings.Replace(good, ":1,", ":[1],", 1),
		"algorithm": strings.Replace(good, "ed25519", "Ed25519", 1), "key null": strings.Replace(good, `"`+enc(pub)+`"`, "null", 1),
		"key zero": record(enc(make([]byte, 32))), "key short": record(enc(pub[:31])), "key private": record(enc(private)), "key unpadded": record(strings.TrimRight(enc(pub), "=")),
		"key newline": record(enc(pub)[:20] + `\n` + enc(pub)[20:]), "key trailing bits": record(string(bits)), "key url": record(strings.Repeat("_", 43) + "="),
	}
	for name, raw := range bad {
		if key, ok := ParseIssuer([]byte(raw)); ok || key != nil {
			t.Fatal("accepted", name)
		}
	}
}
