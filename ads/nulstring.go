package ads

import (
	"bytes"
)

// nulTrimmed truncates b at its first NUL byte.
// Returns b unchanged if it contains no NUL.
func nulTrimmed(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}
