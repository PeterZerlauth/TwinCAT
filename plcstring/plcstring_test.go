package plcstring

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The String/WString types must produce exactly the buffers the ads PLC-string
// codecs produce for the same capacity, round-trip their value through the ads
// decoders, report an oversized Set as an error (and StringOf on a rune outside
// Latin-1 as a panic), and hand the raw buffer to Bytes. The GetString /
// SetString and GetWString / SetWString helpers must keep working on a raw
// buffer without a wrapper.

func TestNewString(t *testing.T) {
	s := NewString(10) // STRING(10): 11-byte buffer
	if len(s.Bytes()) != 11 {
		t.Fatalf("NewString(10) buffer len = %d, want 11", len(s.Bytes()))
	}
	if v, err := s.Get(); err != nil || v != "" {
		t.Errorf("NewString(10).Get() = %q, %v; want empty", v, err)
	}
}

func TestStringOf(t *testing.T) {
	s := StringOf("hello") // auto-sized: 5 chars + NUL = 6 bytes
	if len(s.Bytes()) != 6 {
		t.Errorf("StringOf(\"hello\") buffer len = %d, want 6", len(s.Bytes()))
	}
	want, err := ads.EncodePlcString("hello", 6)
	if err != nil {
		t.Fatalf("EncodePlcString: %v", err)
	}
	if !bytes.Equal(s.Bytes(), want) {
		t.Errorf("StringOf(\"hello\") = %v, want %v", s.Bytes(), want)
	}
	if v, err := s.Get(); err != nil || v != "hello" {
		t.Errorf("Get = %q, %v; want \"hello\"", v, err)
	}
}

func TestStringSetGet(t *testing.T) {
	s := NewString(10)
	if err := s.Set("hello"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if v, err := s.Get(); err != nil || v != "hello" {
		t.Errorf("after Set, Get = %q, %v; want \"hello\"", v, err)
	}
	// Overflow is an error, not a panic, and leaves the value unchanged.
	small := NewString(2)
	if err := small.Set("hello"); err == nil {
		t.Error("Set on a too-small buffer should error")
	}
	if v, err := small.Get(); err != nil || v != "" {
		t.Errorf("value after a failed Set = %q, %v; want unchanged empty", v, err)
	}
	// A rune above U+00FF has no STRING (Latin-1) representation.
	if err := NewString(10).Set("€"); err == nil {
		t.Error("Set with a rune above U+00FF should error")
	}
}

func TestStringBytesAliasing(t *testing.T) {
	s := StringOf("hi")
	b := s.Bytes()
	if len(b) != 3 { // "hi" + NUL
		t.Fatalf("Bytes len = %d, want 3", len(b))
	}
	b[0] = 'b' // Bytes aliases the String's buffer, by design
	if v, err := s.Get(); err != nil || v != "bi" {
		t.Errorf("after mutating Bytes, Get = %q, %v; want \"bi\"", v, err)
	}
}

func TestStringOfEmpty(t *testing.T) {
	s := StringOf("")
	if len(s.Bytes()) != 1 {
		t.Errorf("StringOf(\"\") buffer len = %d, want 1 (NUL only)", len(s.Bytes()))
	}
	if v, err := s.Get(); err != nil || v != "" {
		t.Errorf("Get = %q, %v; want empty", v, err)
	}
}

func TestNewStringNegativePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("NewString(-1) should panic")
		}
	}()
	NewString(-1)
}

func TestStringOfPanicsOnNonLatin1(t *testing.T) {
	// STRING is Latin-1; a rune above U+00FF has no STRING representation.
	defer func() {
		if recover() == nil {
			t.Error("StringOf(\"€\") should panic (rune above U+00FF)")
		}
	}()
	StringOf("€")
}

func TestNewWString(t *testing.T) {
	w := NewWString(4) // WSTRING(4): 10-byte buffer
	if len(w.Bytes()) != 10 {
		t.Fatalf("NewWString(4) buffer len = %d, want 10", len(w.Bytes()))
	}
	if v, err := w.Get(); err != nil || v != "" {
		t.Errorf("NewWString(4).Get() = %q, %v; want empty", v, err)
	}
}

func TestWStringOf(t *testing.T) {
	w := WStringOf("hi") // auto-sized: 2 units + NUL word = 6 bytes
	if len(w.Bytes()) != 6 {
		t.Errorf("WStringOf(\"hi\") buffer len = %d, want 6", len(w.Bytes()))
	}
	want, err := ads.EncodePlcWString("hi", 6)
	if err != nil {
		t.Fatalf("EncodePlcWString: %v", err)
	}
	if !bytes.Equal(w.Bytes(), want) {
		t.Errorf("WStringOf(\"hi\") = %v, want %v", w.Bytes(), want)
	}
	if v, err := w.Get(); err != nil || v != "hi" {
		t.Errorf("Get = %q, %v; want \"hi\"", v, err)
	}
}

func TestWStringSetGet(t *testing.T) {
	w := NewWString(4)
	if err := w.Set("hi"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if v, err := w.Get(); err != nil || v != "hi" {
		t.Errorf("after Set, Get = %q, %v; want \"hi\"", v, err)
	}
	// Overflow is an error, not a panic.
	if err := NewWString(1).Set("hi"); err == nil {
		t.Error("Set on a too-small buffer should error")
	}
}

func TestWStringOfUnicode(t *testing.T) {
	// WSTRING holds any Unicode; a BMP rune is one code unit.
	w := WStringOf("é中") // é + 中 = 2 units + NUL word = 6 bytes
	if len(w.Bytes()) != 6 {
		t.Errorf("WStringOf(unicode) buffer len = %d, want 6", len(w.Bytes()))
	}
	if v, err := w.Get(); err != nil || v != "é中" {
		t.Errorf("Get = %q, %v; want é中", v, err)
	}
	// A fixed capacity still holds the value.
	w2 := NewWString(4)
	if err := w2.Set("é中"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if v, err := w2.Get(); err != nil || v != "é中" {
		t.Errorf("NewWString(4).Set(unicode) Get = %q, %v; want é中", v, err)
	}
}

func TestWStringOfEmpty(t *testing.T) {
	w := WStringOf("")
	if len(w.Bytes()) != 2 {
		t.Errorf("WStringOf(\"\") buffer len = %d, want 2 (NUL word)", len(w.Bytes()))
	}
	if v, err := w.Get(); err != nil || v != "" {
		t.Errorf("Get = %q, %v; want empty", v, err)
	}
}

func TestNewWStringNegativePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("NewWString(-1) should panic")
		}
	}()
	NewWString(-1)
}

// The raw-buffer helpers keep working without a String/WString wrapper — the
// path a RegisterRpc2 handler's [N]byte char array uses.

func TestGetString(t *testing.T) {
	got, err := GetString(StringOf("hello").Bytes())
	if err != nil || got != "hello" {
		t.Errorf("GetString = %q, %v; want \"hello\"", got, err)
	}
}

func TestSetString(t *testing.T) {
	buf := NewString(10).Bytes() // 11-byte zeroed buffer
	if err := SetString(buf, "hello"); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	got, err := GetString(buf)
	if err != nil || got != "hello" {
		t.Errorf("after SetString, GetString = %q, %v; want \"hello\"", got, err)
	}
	// Overflow is an error, not a panic.
	if err := SetString(NewString(2).Bytes(), "hello"); err == nil {
		t.Error("SetString on a too-small buffer should error")
	}
	// Non-Latin-1 is an error for STRING.
	if err := SetString(NewString(10).Bytes(), "€"); err == nil {
		t.Error("SetString with a rune above U+00FF should error")
	}
}

func TestGetWString(t *testing.T) {
	got, err := GetWString(WStringOf("hi").Bytes())
	if err != nil || got != "hi" {
		t.Errorf("GetWString = %q, %v; want \"hi\"", got, err)
	}
}

func TestSetWString(t *testing.T) {
	buf := NewWString(4).Bytes() // 10-byte zeroed buffer
	if err := SetWString(buf, "hi"); err != nil {
		t.Fatalf("SetWString: %v", err)
	}
	got, err := GetWString(buf)
	if err != nil || got != "hi" {
		t.Errorf("after SetWString, GetWString = %q, %v; want \"hi\"", got, err)
	}
	// Overflow is an error, not a panic.
	if err := SetWString(NewWString(1).Bytes(), "hi"); err == nil {
		t.Error("SetWString on a too-small buffer should error")
	}
	// An invalid (odd) buffer is an error.
	if err := SetWString([]byte{1, 2, 3}, "hi"); err == nil {
		t.Error("SetWString with an odd-length buffer should error")
	}
}
