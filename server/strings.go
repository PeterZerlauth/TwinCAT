package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// String returns the PLC STRING buffer for a symbol that holds up to nChars
// characters — the buffer of a STRING(nChars) symbol: nChars+1 bytes of
// Latin-1 text, a NUL terminator, and zero padding. It is the ergonomic
// form of ads.EncodePlcString for symbol-table setup: give it the character
// capacity and the text, and it returns the ready-to-use buffer, so you
// write String(10, "hello") instead of hand-coding the NUL-padded bytes.
//
// It panics if s needs more than nChars characters or holds a rune above
// U+00FF (STRING is Latin-1 — use WString for Unicode). That is a setup
// mistake that must surface at once, like regexp.MustCompile.
func String(nChars int, s string) []byte {
	b, err := ads.EncodePlcString(s, nChars+1)
	if err != nil {
		panic("server: String: " + err.Error())
	}
	return b
}

// WString returns the PLC WSTRING buffer for a symbol that holds up to
// nChars characters — the buffer of a WSTRING(nChars) symbol: 2*(nChars+1)
// bytes of UTF-16LE text, a NUL word, and zero padding. It is the ergonomic
// form of ads.EncodePlcWString for symbol-table setup, so you write
// WString(4, "hi") instead of hand-coding the UTF-16LE bytes.
//
// It panics if s needs more than nChars UTF-16 code units (a rune outside
// the BMP counts as two), like String.
func WString(nChars int, s string) []byte {
	b, err := ads.EncodePlcWString(s, 2*(nChars+1))
	if err != nil {
		panic("server: WString: " + err.Error())
	}
	return b
}
