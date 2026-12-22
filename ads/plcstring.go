package ads

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

// PLC string wire format: STRING(n) and WSTRING(n) are fixed-size,
// NUL-terminated buffers with NO length header (Beckhoff TC3 ADS .NET
// manual §5.2; Apache PLC4X and pyads agree):
//
//	STRING(n)  occupies n+1 bytes    — n bytes of Latin-1 text + NUL
//	WSTRING(n) occupies 2*(n+1) bytes — n UTF-16LE code units + NUL word
//
// Unused buffer space is zero-padded; readers stop at the first NUL.
// EncodePlcString and EncodePlcWString take the total buffer size (the
// symbol's wire size, 81 for STRING(80)) and return exactly that many
// bytes; DecodePlcString and DecodePlcWString stop at the first NUL and
// return the text as a Go string.

// EncodePlcString encodes s as a PLC STRING buffer of size bytes (the
// buffer for STRING(size-1)). The text maps byte-for-byte onto Latin-1:
// every rune must fit in a byte (≤ U+00FF); wider runes have no STRING
// representation and are rejected — use WSTRING for those. The result is
// exactly size bytes: the text, a NUL terminator, and zero padding.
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
			return nil, fmt.Errorf("ads: encode STRING: %q contains rune %q above U+00FF (STRING is Latin-1); use WSTRING for Unicode", s, r)
		}
		out[n] = byte(r)
		n++
		i += w
	}
	return out, nil
}

// DecodePlcString decodes a PLC STRING buffer (see EncodePlcString): the
// text runs to the first NUL byte, or to the end of the buffer when it
// holds no NUL (an unterminated buffer is read whole, like the C++ and
// .NET reference readers). The bytes are Latin-1; they map onto Go's
// UTF-8 string model one byte per rune. An empty buffer is an error.
func DecodePlcString(b []byte) (string, error) {
	if len(b) == 0 {
		return "", fmt.Errorf("ads: decode STRING: empty buffer")
	}
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	// Latin-1 → UTF-8: bytes < 0x80 pass through, the rest encode as the
	// two-byte UTF-8 sequence of the rune with that code point.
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

// EncodePlcWString encodes s as a PLC WSTRING buffer of size bytes (the
// buffer for WSTRING(size/2-1)). size must be even and ≥ 2 (UTF-16LE code
// units plus the NUL word). The result is exactly size bytes: the UTF-16LE
// text, a NUL word, and zero padding.
func EncodePlcWString(s string, size int) ([]byte, error) {
	if size < 2 || size%2 != 0 {
		return nil, fmt.Errorf("ads: encode WSTRING: buffer size %d invalid (need an even size ≥ 2: UTF-16 code units + NUL word)", size)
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

// DecodePlcWString decodes a PLC WSTRING buffer (see EncodePlcWString):
// UTF-16LE code units up to the first NUL word, or to the end of the
// buffer when it holds no NUL. The buffer length must be even; an empty
// buffer is an error. Unpaired surrogates decode to U+FFFD.
func DecodePlcWString(b []byte) (string, error) {
	if len(b) == 0 {
		return "", fmt.Errorf("ads: decode WSTRING: empty buffer")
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
