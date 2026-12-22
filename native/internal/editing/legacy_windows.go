//go:build windows

package editing

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// Preserve legacy escapes before encoding/json can replace lone surrogates.
// The internal prefix is NUL. A real escaped NUL always becomes NUL+"z".
// All data, including request arguments, passes through this translation.
func unit(b []byte) int {
	if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
		return -1
	}
	n, e := strconv.ParseUint(string(b[2:6]), 16, 16)
	if e != nil {
		return -1
	}
	return int(n)
}
func protect(b []byte) []byte {
	var out bytes.Buffer
	quoted := false
	for i := 0; i < len(b); {
		c := b[i]
		if quoted && c == '\\' && i+1 < len(b) {
			n := unit(b[i:])
			if n == 0 {
				out.WriteString("\\u0000z")
				i += 6
				continue
			}
			if n >= 0xd800 && n <= 0xdfff {
				low := unit(b[i+6:])
				if n < 0xdc00 && low >= 0xdc00 && low <= 0xdfff {
					out.Write(b[i : i+12])
					i += 12
					continue
				}
				out.WriteString("\\u0000s" + strconv.FormatInt(int64(n), 16))
				i += 6
				continue
			}
			out.Write(b[i : i+2])
			i += 2
			continue
		}
		if c == '"' {
			quoted = !quoted
		}
		if !quoted && (c == 'N' || c == 'I' || c == '-') {
			found := false
			for _, name := range []string{"NaN", "Infinity", "-Infinity"} {
				if bytes.HasPrefix(b[i:], []byte(name)) {
					tail := bytes.TrimLeft(b[i+len(name):], " \t\r\n")
					if len(tail) > 0 && tail[0] == ':' {
						break
					}
					out.WriteString("\"\\u0000f" + name + "\"")
					i += len(name)
					found = true
					break
				}
			}
			if found {
				continue
			}
		}
		out.WriteByte(c)
		i++
	}
	return out.Bytes()
}

type nonfinite string

func (n nonfinite) MarshalJSON() ([]byte, error) { return json.Marshal("\x00f" + string(n)) }

func normalized(v any) any {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "\x00f") {
			return nonfinite(x[2:])
		}
	case json.Number:
		s := x.String()
		if s == "-0" {
			return json.Number("0")
		}
		if !strings.ContainsAny(s, "eE.") {
			return x
		}
		f, _ := strconv.ParseFloat(s, 64)
		if math.IsInf(f, 1) {
			return nonfinite("Infinity")
		}
		if math.IsInf(f, -1) {
			return nonfinite("-Infinity")
		}
		a := math.Abs(f)
		if a >= 1e16 || a != 0 && a < 1e-4 {
			return json.Number(strconv.FormatFloat(f, 'e', -1, 64))
		}
		s = strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return json.Number(s)
	case object:
		for k, item := range x {
			x[k] = normalized(item)
		}
	case []any:
		for i, item := range x {
			x[i] = normalized(item)
		}
	}
	return v
}

// Return the original lexical form for the wire. Surrogates are legal on
// the escaped wire, but cannot be saved as UTF-8 in the legacy store.
func restore(b []byte) ([]byte, bool) {
	out := make([]byte, 0, len(b))
	lone := false
	for i := 0; i < len(b); {
		if b[i] == '"' && bytes.HasPrefix(b[i:], []byte("\"\\u0000f")) {
			end := bytes.IndexByte(b[i+8:], '"')
			if end >= 0 && validConstant(string(b[i+8:i+8+end])) {
				out = append(out, b[i+8:i+8+end]...)
				i += 9 + end
				continue
			}
		}
		if b[i] == '\\' && i+1 < len(b) {
			if bytes.HasPrefix(b[i:], []byte("\\u0000s")) && len(b)-i >= 11 {
				n, err := strconv.ParseUint(string(b[i+7:i+11]), 16, 16)
				if err != nil || n < 0xd800 || n > 0xdfff {
					return nil, true
				}
				out = append(out, '\\', 'u')
				out = append(out, b[i+7:i+11]...)
				i += 11
				lone = true
				continue
			}
			if bytes.HasPrefix(b[i:], []byte("\\u0000z")) {
				out = append(out, "\\u0000"...)
				i += 7
				continue
			}
			out = append(out, b[i:i+2]...)
			i += 2
			continue
		}
		out = append(out, b[i])
		i++
	}
	return out, lone
}

func validConstant(s string) bool { return s == "NaN" || s == "Infinity" || s == "-Infinity" }
