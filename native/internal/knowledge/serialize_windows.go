package knowledge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Quote Unicode directly, including HTML punctuation and line separators.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\b':
			b.WriteString("\\b")
		case '\f':
			b.WriteString("\\f")
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		default:
			if r < 32 {
				fmt.Fprintf(&b, "\\u%04x", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Input is a validated JSON value. Retain extra fields in their original order.
func normalized(raw []byte) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case ' ', '\n', '\r', '\t':
			continue
		case ',', ':':
			b.WriteByte(raw[i])
			b.WriteByte(' ')
		case '"':
			start := i
			for i++; raw[i] != '"'; i++ {
				if raw[i] == '\\' {
					i++
				}
			}
			var s string
			json.Unmarshal(raw[start:i+1], &s)
			b.WriteString(quote(s))
		default:
			b.WriteByte(raw[i])
		}
	}
	return b.String()
}

func (r Record) serialized(current *bool) string {
	keys := r.keys
	if current != nil {
		keys = append([]string{}, keys...)
		for _, key := range []string{"trust", "current"} {
			if r.values[key] == nil {
				keys = append(keys, key)
			}
		}
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range keys {
		if i != 0 {
			b.WriteString(", ")
		}
		b.WriteString(quote(k) + ": ")
		switch {
		case current != nil && k == "trust":
			b.WriteString(`"unverified"`)
		case current != nil && k == "current":
			fmt.Fprint(&b, *current)
		default:
			b.WriteString(normalized(r.values[k]))
		}
	}
	b.WriteByte('}')
	return b.String()
}
