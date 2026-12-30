package symbol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

// PLC strings are fixed-size NUL-terminated buffers
// with no length header; readers stop at the first NUL.

// EncodePlcString encodes s as a PLC STRING buffer.
// Latin-1 only; result is exactly size bytes.
func EncodePlcString(s string, size int) ([]byte, error) {
	if size < 1 {
		return nil, fmt.Errorf("ads: encode STRING: buffer size %d too small (need ≥ 1 byte for the NUL)", size)
	}
	if utf8.RuneCountInString(s) > size-1 {
		return nil, fmt.Errorf("ads: encode STRING: %q needs %d bytes, buffer holds %d", s, utf8.RuneCountInString(s)+1, size)
	}
	out := make([]byte, size) // NUL terminator + zero padding pre-placed
	n := 0                    // output position: one byte per rune
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && w <= 1 {
			return nil, fmt.Errorf("ads: encode STRING: invalid UTF-8 in %q at byte %d", s, i)
		}
		if r > 0xFF {
			return nil, fmt.Errorf("ads: encode STRING: %q contains rune %q "+
				"above U+00FF (STRING is Latin-1); use WSTRING for Unicode", s, r)
		}
		out[n] = byte(r)
		n++
		i += w
	}
	return out, nil
}

// DecodePlcString decodes a PLC STRING buffer.
// Latin-1 bytes to UTF-8; stops at first NUL.
func DecodePlcString(b []byte) (string, error) {
	if len(b) == 0 {
		return "", errors.New("ads: decode STRING: empty buffer")
	}
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	// Map Latin-1 bytes onto UTF-8 (two bytes if ≥0x80).
	out := make([]byte, 0, 2*len(b))
	for _, v := range b {
		if v < utf8.RuneSelf {
			out = append(out, v)
		} else {
			out = append(out, 0xC0|v>>6, 0x80|v&0x3F)
		}
	}
	return string(out), nil
}

// EncodePlcWString encodes s as a PLC WSTRING buffer.
// UTF-16LE; size must be even and ≥ 2.
func EncodePlcWString(s string, size int) ([]byte, error) {
	if size < 2 || size%2 != 0 {
		return nil, fmt.Errorf("ads: encode WSTRING: buffer size %d invalid "+
			"(need an even size ≥ 2: UTF-16 code units + NUL word)", size)
	}
	units := utf16.Encode([]rune(s))
	if len(units) > size/2-1 {
		return nil, fmt.Errorf("ads: encode WSTRING: %q needs %d bytes, buffer holds %d", s, 2*(len(units)+1), size)
	}
	out := make([]byte, size) // NUL word + zero padding pre-placed
	for i, u := range units {
		binary.LittleEndian.PutUint16(out[2*i:], u)
	}
	return out, nil
}

// DecodePlcWString decodes a PLC WSTRING buffer.
// UTF-16LE to first NUL word; odd length is an error.
func DecodePlcWString(b []byte) (string, error) {
	if len(b) == 0 {
		return "", errors.New("ads: decode WSTRING: empty buffer")
	}
	if len(b)%2 != 0 {
		return "", fmt.Errorf("ads: decode WSTRING: odd buffer length %d (WSTRING holds UTF-16LE code units)", len(b))
	}
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u := binary.LittleEndian.Uint16(b[i:])
		if u == 0 {
			break // NUL word terminator
		}
		units = append(units, u)
	}
	return string(utf16.Decode(units)), nil
}
