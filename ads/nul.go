package ads

import (
	"bytes"
	"fmt"
)

// NUL-terminated string handling shared by payload and symbol parsing.
//
// The wire has two flavours of NUL-terminated string:
//
//   - fixed-size NUL-padded fields (e.g. the 16-byte device name in a
//     ReadDeviceInfo response): the string ends at the first NUL, use
//     nulTrimmed;
//   - length-delimited strings followed by a NUL (e.g. symbol entry
//     name/type/comment): the declared length governs, use parseNulString.
//     Embedded NULs inside the declared length are preserved, matching the
//     C++ reference (SymbolEntry::Parse builds std::string(ptr, length)).

// nulTrimmed returns b truncated at the first NUL byte: the C string stored
// in a NUL-terminated or NUL-padded wire field. If b contains no NUL, b is
// returned unchanged.
func nulTrimmed(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// parseNulString reads one length-delimited NUL-terminated string from the
// front of b and returns the string (without the NUL) plus the remainder of
// b after the terminator. The declared length must fit together with its
// NUL byte. Embedded NULs inside the declared length are preserved.
func parseNulString(b []byte, length int) (string, []byte, error) {
	if length >= len(b) {
		return "", nil, fmt.Errorf("ads: corrupt string length %d", length)
	}
	s := string(b[:length])
	return s, b[length+1:], nil
}
