// Package plcstring provides ergonomic helpers for the PLC STRING and
// WSTRING symbol types — the Beckhoff IEC 61131-3 character types that ride
// the ADS wire as fixed, NUL-terminated buffers. It wraps the low-level ads
// codecs (ads.EncodePlcString / DecodePlcString / EncodePlcWString /
// DecodePlcWString) so callers work in characters and Go strings instead of
// hand-coding Latin-1 / UTF-16LE byte layouts.
//
// A STRING(nChars) symbol holds nChars characters plus a NUL in a
// nChars+1-byte buffer (Latin-1, one byte per character); a WSTRING(nChars)
// symbol holds nChars UTF-16 code units plus a NUL word in a 2*(nChars+1)-
// byte buffer. The String/WString declaration helpers build those buffers for
// symbol-table setup; GetString/SetString and GetWString/SetWString read and
// write the value inside an existing buffer.
package plcstring

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// String returns the PLC STRING buffer for a symbol that holds up to nChars
// characters — the buffer of a STRING(nChars) symbol: nChars+1 bytes of
// Latin-1 text, a NUL terminator, and zero padding. It is the ergonomic form
// of ads.EncodePlcString for symbol-table setup: give it the character
// capacity and the text, and it returns the ready-to-use buffer, so you write
// String(10, "hello") instead of hand-coding the NUL-padded bytes.
//
// It panics if s needs more than nChars characters or holds a rune above
// U+00FF (STRING is Latin-1 — use WString for Unicode). That is a setup
// mistake that must surface at once, like regexp.MustCompile.
func String(nChars int, s string) []byte {
	b, err := ads.EncodePlcString(s, nChars+1)
	if err != nil {
		panic("plcstring: String: " + err.Error())
	}
	return b
}

// WString returns the PLC WSTRING buffer for a symbol that holds up to nChars
// characters — the buffer of a WSTRING(nChars) symbol: 2*(nChars+1) bytes of
// UTF-16LE text, a NUL word, and zero padding. It is the ergonomic form of
// ads.EncodePlcWString for symbol-table setup, so you write WString(4, "hi")
// instead of hand-coding the UTF-16LE bytes.
//
// It panics if s needs more than nChars UTF-16 code units (a rune outside the
// BMP counts as two), like String.
func WString(nChars int, s string) []byte {
	b, err := ads.EncodePlcWString(s, 2*(nChars+1))
	if err != nil {
		panic("plcstring: WString: " + err.Error())
	}
	return b
}

// GetString returns the Go string stored in a PLC STRING buffer (the value of
// a STRING symbol): the text runs to the first NUL byte, exactly like
// ads.DecodePlcString. An empty buffer is an error.
func GetString(buf []byte) (string, error) {
	return ads.DecodePlcString(buf)
}

// SetString encodes s into a PLC STRING buffer in place — the value of a
// STRING symbol. The buffer must be large enough for s (its length is the
// declared STRING buffer size); the text is written as Latin-1, NUL-terminated
// and zero-padded, overwriting buf. It returns an error (not a panic) if s is
// too long for buf or holds a rune above U+00FF, so a runtime write can fail
// gracefully.
func SetString(buf []byte, s string) error {
	enc, err := ads.EncodePlcString(s, len(buf))
	if err != nil {
		return err
	}
	copy(buf, enc)
	return nil
}

// GetWString returns the Go string stored in a PLC WSTRING buffer (the value
// of a WSTRING symbol): the UTF-16LE text runs to the first NUL word, exactly
// like ads.DecodePlcWString. An empty buffer is an error.
func GetWString(buf []byte) (string, error) {
	return ads.DecodePlcWString(buf)
}

// SetWString encodes s into a PLC WSTRING buffer in place — the value of a
// WSTRING symbol. The buffer must be a valid WSTRING buffer (even length ≥ 2)
// large enough for s; the text is written as UTF-16LE, NUL-terminated and
// zero-padded, overwriting buf. It returns an error (not a panic) if buf is
// invalid or s is too long, so a runtime write can fail gracefully.
func SetWString(buf []byte, s string) error {
	enc, err := ads.EncodePlcWString(s, len(buf))
	if err != nil {
		return err
	}
	copy(buf, enc)
	return nil
}
