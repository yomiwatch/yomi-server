package subs

import (
	"bytes"
	"encoding/binary"
	"unicode/utf16"
	"unicode/utf8"
)

// cp1252 maps bytes 0x80-0x9F of windows-1252 (the rest equals Latin-1).
var cp1252 = [32]rune{0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8D, 0x017D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178}

// ToUTF8 converts the bytes of a subtitle file to UTF-8: a UTF-8 or UTF-16
// byte order mark is honoured, valid UTF-8 is kept, anything else is read
// as windows-1252.
func ToUTF8(b []byte) []byte {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return b[3:]
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		var order binary.ByteOrder = binary.LittleEndian
		if b[0] == 0xFE {
			order = binary.BigEndian
		}
		b = b[2:]
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = order.Uint16(b[2*i:])
		}
		return []byte(string(utf16.Decode(u)))
	case utf8.Valid(b):
		return b
	}
	out := make([]rune, len(b))
	for i, c := range b {
		if c >= 0x80 && c < 0xA0 {
			out[i] = cp1252[c-0x80]
		} else {
			out[i] = rune(c)
		}
	}
	return []byte(string(out))
}
