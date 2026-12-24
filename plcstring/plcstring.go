// Package plcstring provides ergonomic helpers for the PLC STRING and
// WSTRING symbol types — the Beckhoff IEC 61131-3 character types that ride
// the ADS wire as fixed, NUL-terminated buffers. It wraps the low-level ads
// codecs (ads.EncodePlcString / DecodePlcString / EncodePlcWString /
// DecodePlcWString) so callers work in characters and Go strings instead of
// hand-coding Latin-1 / UTF-16LE byte layouts.
//
// A STRING(nChars) symbol holds nChars characters plus a NUL in a
// nChars+1-byte buffer (Latin-1, one byte per character); a WSTRING(nChars)
// symbol holds nChars UTF-16 code units plus a NUL word in a 2*(nChars+1)-byte
// buffer.
//
// The String and WString types model such a buffer together with its value:
// build one with NewString (a fixed capacity, filled later with Set) or
// StringOf (auto-sized to a value you already have), read the text with Get,
// write it with Set, and hand the raw buffer to the symbol table with Bytes:
//
//	g := plcstring.NewString(10)
//	_ = g.Set("hello")
//	s.AddSymbol("MAIN.sGreeting", ads.DTString, g.Bytes())
//
// The GetString/SetString and GetWString/SetWString helpers work directly on a
// raw buffer you already hold — for example a handler's [N]byte char array —
// without a String/WString wrapper.
package plcstring

import (
	"unicode/utf16"
	"unicode/utf8"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// String is a PLC STRING buffer: Latin-1 text, NUL-terminated, in a fixed
// number of bytes. It models the value of a STRING(nChars) symbol — the buffer
// is nChars+1 bytes (nChars characters plus the NUL). Build one with NewString
// or StringOf, read the text with Get, write it with Set, and pass the raw
// buffer to the symbol table with Bytes.
type String struct {
	buf []byte
}

// WString is a PLC WSTRING buffer: UTF-16LE text, NUL-terminated, in a fixed
// number of bytes. It models the value of a WSTRING(nChars) symbol — the
// buffer is 2*(nChars+1) bytes (nChars UTF-16 code units plus the NUL word).
// Build one with NewWString or WStringOf, read the text with Get, write it
// with Set, and pass the raw buffer to the symbol table with Bytes.
type WString struct {
	buf []byte
}

// NewString returns an empty String with the capacity of a STRING(nChars)
// symbol: a nChars+1-byte buffer (nChars characters plus the NUL), zero-filled
// so Get returns the empty string. Use it to declare a symbol and fill it
// later with Set. It panics on a negative capacity, a setup mistake.
func NewString(nChars int) *String {
	if nChars < 0 {
		panic("plcstring: NewString: negative capacity")
	}
	return &String{buf: make([]byte, nChars+1)}
}

// StringOf returns a String auto-sized to hold s exactly — the smallest
// STRING buffer that fits s, with no spare capacity. It is the convenient form
// of NewString(n) followed by Set when you know the value up front and do not
// need a particular declared capacity.
//
// It panics if s holds a rune above U+00FF: STRING is Latin-1 and has no
// representation for wider runes (use WString for Unicode). That is a setup
// mistake that must surface at once, like regexp.MustCompile.
func StringOf(s string) *String {
	b, err := ads.EncodePlcString(s, utf8.RuneCountInString(s)+1)
	if err != nil {
		panic("plcstring: StringOf: " + err.Error())
	}
	return &String{buf: b}
}

// Set writes v into the String, replacing its current value. It returns an
// error (not a panic) if v is too long for the buffer or holds a rune above
// U+00FF, so a runtime write can fail gracefully; on error the buffer is left
// unchanged.
func (s *String) Set(v string) error {
	enc, err := ads.EncodePlcString(v, len(s.buf))
	if err != nil {
		return err
	}
	copy(s.buf, enc)
	return nil
}

// Get returns the text stored in the String — the value of the symbol it
// models. The text runs to the first NUL byte, exactly like
// ads.DecodePlcString. An empty buffer is an error.
func (s *String) Get() (string, error) {
	return ads.DecodePlcString(s.buf)
}

// Bytes returns the String's raw PLC buffer (nChars+1 bytes), ready to hand to
// the symbol table, for example
// s.AddSymbol("MAIN.x", ads.DTString, greeting.Bytes()). The returned slice
// aliases the String's buffer; the symbol table copies it on Add, so later
// changes to the String do not affect an already-registered symbol.
func (s *String) Bytes() []byte {
	return s.buf
}

// NewWString returns an empty WString with the capacity of a WSTRING(nChars)
// symbol: a 2*(nChars+1)-byte buffer (nChars UTF-16 code units plus the NUL
// word), zero-filled so Get returns the empty string. It panics on a negative
// capacity, a setup mistake.
func NewWString(nChars int) *WString {
	if nChars < 0 {
		panic("plcstring: NewWString: negative capacity")
	}
	return &WString{buf: make([]byte, 2*(nChars+1))}
}

// WStringOf returns a WString auto-sized to hold s exactly — the smallest
// WSTRING buffer that fits s. It is the convenient form of NewWString(n)
// followed by Set when you know the value up front. WSTRING holds any Unicode,
// so unlike StringOf it never rejects the content.
func WStringOf(s string) *WString {
	units := utf16.Encode([]rune(s))
	b, err := ads.EncodePlcWString(s, 2*(len(units)+1))
	if err != nil {
		panic("plcstring: WStringOf: " + err.Error())
	}
	return &WString{buf: b}
}

// Set writes v into the WString, replacing its current value. It returns an
// error (not a panic) if v is too long for the buffer, so a runtime write can
// fail gracefully; on error the buffer is left unchanged.
func (s *WString) Set(v string) error {
	enc, err := ads.EncodePlcWString(v, len(s.buf))
	if err != nil {
		return err
	}
	copy(s.buf, enc)
	return nil
}

// Get returns the text stored in the WString — the value of the symbol it
// models. The UTF-16LE text runs to the first NUL word, exactly like
// ads.DecodePlcWString. An empty buffer is an error.
func (s *WString) Get() (string, error) {
	return ads.DecodePlcWString(s.buf)
}

// Bytes returns the WString's raw PLC buffer (2*(nChars+1) bytes), ready to
// hand to the symbol table. The returned slice aliases the WString's buffer;
// the symbol table copies it on Add.
func (s *WString) Bytes() []byte {
	return s.buf
}

// GetString returns the Go string stored in a PLC STRING buffer (the value of
// a STRING symbol): the text runs to the first NUL byte, exactly like
// ads.DecodePlcString. An empty buffer is an error. It works on a raw buffer
// without a String wrapper; for an owned, typed buffer use String.Get.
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
// like ads.DecodePlcWString. An empty buffer is an error. It works on a raw
// buffer without a WString wrapper; for an owned, typed buffer use
// WString.Get.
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
