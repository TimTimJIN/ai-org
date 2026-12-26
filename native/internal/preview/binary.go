package preview

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

func binaryPreview(b []byte, ext string, size int64) (string, string) {
	has := func(s string) bool { return bytes.HasPrefix(b, []byte(s)) }
	var format, kind, label string
	var w, h int64
	switch {
	case has("\x89PNG\r\n\x1a\n"):
		format = "PNG"
		if len(b) >= 24 && string(b[12:16]) == "IHDR" {
			w = int64(binary.BigEndian.Uint32(b[16:]))
			h = int64(binary.BigEndian.Uint32(b[20:]))
		}
	case has("GIF87a"), has("GIF89a"):
		format = "GIF"
		if len(b) >= 10 {
			w, h = le16(b[6:]), le16(b[8:])
		}
	case has("\xff\xd8"):
		format = "JPEG"
		w, h = jpegSize(b[2:])
	case has("RIFF") && len(b) >= 12 && string(b[8:12]) == "WEBP":
		format = "WebP"
		w, h = webpSize(b)
	case has("MZ"), has("\x7fELF"), has("#!"), has("\xcf\xfa\xed\xfe"), has("\xfe\xed\xfa\xcf"), has("\xce\xfa\xed\xfe"), has("\xfe\xed\xfa\xce"):
		kind, label = "program", "プログラム"
	case has("%PDF-"):
		kind, label = "pdf", "PDF"
	case has("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"):
		kind, label = "office", "Office"
	case has("PK\x03\x04"), has("PK\x05\x06"), has("PK\x07\x08"):
		if ext == "office" {
			kind, label = "office", "ZIP形式（拡張子は Office）"
		} else {
			kind, label = "archive", "ZIP形式"
		}
	case has("\x1f\x8b"), has("7z\xbc\xaf\x27\x1c"), has("Rar!\x1a\x07"), has("BZh"), has("\xfd7zXZ\x00"), len(b) >= 262 && string(b[257:262]) == "ustar":
		kind, label = "archive", "アーカイブ"
	default:
		return "", ""
	}
	if format != "" {
		if w < 1 || h < 1 || w > 100000 || h > 100000 {
			return "image", format + "（寸法を読めない）"
		}
		return "image", fmt.Sprintf("%s %d×%d", format, w, h)
	}
	return kind, fmt.Sprintf("%s（%d バイト）", label, size)
}

// A prefix can end after the SOF dimensions but before the scan.
func jpegSize(b []byte) (int64, int64) {
	for len(b) >= 2 && b[0] == 0xff {
		if b[1] == 0xff {
			b = b[1:]
			continue
		}
		marker := b[1]
		b = b[2:]
		if marker == 0xda || marker == 0xd9 || len(b) < 2 {
			break
		}
		n := int(binary.BigEndian.Uint16(b))
		if marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc {
			if n >= 7 && len(b) >= 7 {
				return int64(binary.BigEndian.Uint16(b[5:])), int64(binary.BigEndian.Uint16(b[3:]))
			}
			break
		}
		if n < 2 || n > len(b) {
			break
		}
		b = b[n:]
	}
	return 0, 0
}

func le16(b []byte) int64 { return int64(binary.LittleEndian.Uint16(b)) }

func webpSize(b []byte) (int64, int64) {
	if len(b) < 16 {
		return 0, 0
	}
	switch string(b[12:16]) {
	case "VP8X":
		if len(b) >= 30 {
			return 1 + le16(b[24:]) + int64(b[26])<<16, 1 + le16(b[27:]) + int64(b[29])<<16
		}
	case "VP8L":
		if len(b) >= 25 && b[20] == 0x2f {
			v := binary.LittleEndian.Uint32(b[21:])
			return 1 + int64(v&0x3fff), 1 + int64(v>>14&0x3fff)
		}
	case "VP8 ":
		if len(b) >= 30 && string(b[23:26]) == "\x9d\x01\x2a" {
			return le16(b[26:]) & 0x3fff, le16(b[28:]) & 0x3fff
		}
	}
	return 0, 0
}
