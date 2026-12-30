package ads

import (
	"bytes"
	"fmt"
)

// NUL-terminated strings come in two wire flavours:
// NUL-padded fields and length-delimited ones.

// nulTrimmed truncates b at its first NUL byte.
// Returns b unchanged if it contains no NUL.
func nulTrimmed(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// parseNulString reads a length-delimited NUL string
// Returns the string (no NUL) plus rest of b.
func parseNulString(b []byte, length int) (string, []byte, error) {
	if length >= len(b) {
		return "", nil, fmt.Errorf("ads: corrupt string length %d", length)
	}
	s := string(b[:length])
	return s, b[length+1:], nil
}
