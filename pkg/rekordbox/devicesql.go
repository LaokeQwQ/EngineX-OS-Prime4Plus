package rekordbox

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// DeviceSQL string encodings (see Deep Symmetry crate-digger rekordbox_pdb.ksy).
const (
	strKindLongASCII = 0x40
	strKindLongUTF16 = 0x90
)

var errShortString = errors.New("rekordbox: truncated DeviceSQL string")

// cp1252Table maps Windows-1252 bytes 0x80..0x9F to their Unicode code points.
// Undefined slots (0x81, 0x8D, 0x8F, 0x90, 0x9D) preserve their byte value.
var cp1252Table = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

// decodeDeviceSQLASCII trims trailing NUL padding, preserves valid ASCII/UTF-8
// bytes, and decodes legacy CP1252 / Latin-1 high bytes (0x80..0xFF) to UTF-8.
func decodeDeviceSQLASCII(body []byte) string {
	for len(body) > 0 && body[len(body)-1] == 0 {
		body = body[:len(body)-1]
	}
	if utf8.Valid(body) {
		return string(body)
	}
	var b strings.Builder
	b.Grow(len(body) * 2)
	for _, c := range body {
		if c >= 0x80 && c <= 0x9f {
			b.WriteRune(cp1252Table[c-0x80])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

// readDeviceSQLString decodes the DeviceSQL string starting at buf[off].
func readDeviceSQLString(buf []byte, off int) (string, error) {
	if off < 0 || off >= len(buf) {
		return "", errShortString
	}
	kind := buf[off]
	if kind&1 == 1 { // short ASCII: length (incl. header byte) in the upper 7 bits
		n := int(kind >> 1)
		if n == 0 {
			return "", nil
		}
		if off+n > len(buf) {
			return "", errShortString
		}
		return decodeDeviceSQLASCII(buf[off+1 : off+n]), nil
	}
	if off+4 > len(buf) {
		return "", errShortString
	}
	n := int(binary.LittleEndian.Uint16(buf[off+1:]))
	if n < 4 || off+n > len(buf) {
		return "", errShortString
	}
	body := buf[off+4 : off+n]
	switch kind {
	case strKindLongASCII:
		return decodeDeviceSQLASCII(body), nil
	case strKindLongUTF16:
		if len(body)%2 != 0 {
			body = body[:len(body)-1]
		}
		ascii := true
		for i := 0; i < len(body)/2; i++ {
			c := binary.LittleEndian.Uint16(body[2*i:])
			if c > 0x7f {
				ascii = false
				break
			}
		}
		if ascii {
			var asciiBody strings.Builder
			asciiBody.Grow(len(body) / 2)
			for i := 0; i < len(body)/2; i++ {
				asciiBody.WriteByte(byte(binary.LittleEndian.Uint16(body[2*i:])))
			}
			return strings.TrimRight(asciiBody.String(), "\x00"), nil
		}
		u := make([]uint16, len(body)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(body[2*i:])
		}
		return strings.TrimRight(string(utf16.Decode(u)), "\x00"), nil
	default:
		return "", fmt.Errorf("rekordbox: unknown DeviceSQL string kind 0x%02x", kind)
	}
}

const (
	maxDeviceSQLLongASCIIBody  = 0xffff - 4
	maxDeviceSQLLongUTF16Units = (0xffff - 4) / 2
)

// EncodeDeviceSQLString encodes s the way rekordbox does: short ASCII when it
// fits, long ASCII for longer ASCII and UTF-16LE for anything non-ASCII.
func EncodeDeviceSQLString(s string) []byte {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	switch {
	case ascii && len(s)+1 <= 0x7f:
		return append([]byte{byte((len(s)+1)<<1 | 1)}, s...)
	case ascii:
		if len(s) > maxDeviceSQLLongASCIIBody {
			s = s[:maxDeviceSQLLongASCIIBody]
		}
		out := make([]byte, 4, 4+len(s))
		out[0] = strKindLongASCII
		binary.LittleEndian.PutUint16(out[1:], uint16(4+len(s)))
		return append(out, s...)
	default:
		u := utf16.Encode([]rune(s))
		if len(u) > maxDeviceSQLLongUTF16Units {
			u = u[:maxDeviceSQLLongUTF16Units]
			if len(u) > 0 && u[len(u)-1] >= 0xd800 && u[len(u)-1] <= 0xdbff {
				u = u[:len(u)-1]
			}
		}
		out := make([]byte, 4+2*len(u))
		out[0] = strKindLongUTF16
		binary.LittleEndian.PutUint16(out[1:], uint16(len(out)))
		for i, c := range u {
			binary.LittleEndian.PutUint16(out[4+2*i:], c)
		}
		return out
	}
}
