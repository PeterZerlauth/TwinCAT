package plcstring

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The String/WString declaration helpers must produce exactly the buffers the
// ads PLC-string codecs produce for the same capacity, round-trip through the
// decoders, and panic on a capacity/content mismatch. The Get/Set helpers must
// round-trip the value in an existing buffer and report overflow as an error.

func TestStringHelper(t *testing.T) {
	got := String(10, "hello") // STRING(10): 11-byte buffer
	want, err := ads.EncodePlcString("hello", 11)
	if err != nil {
		t.Fatalf("EncodePlcString: %v", err)
	}
	if !bytes.Equal(got, want) || len(got) != 11 {
		t.Errorf("String(10,\"hello\") = %v (len %d), want %v (len 11)", got, len(got), want)
	}
	if s, err := ads.DecodePlcString(got); err != nil || s != "hello" {
		t.Errorf("decode = %q, %v; want \"hello\"", s, err)
	}
}

func TestWStringHelper(t *testing.T) {
	got := WString(4, "hi") // WSTRING(4): 10-byte buffer
	want, err := ads.EncodePlcWString("hi", 10)
	if err != nil {
		t.Fatalf("EncodePlcWString: %v", err)
	}
	if !bytes.Equal(got, want) || len(got) != 10 {
		t.Errorf("WString(4,\"hi\") = %v (len %d), want %v (len 10)", got, len(got), want)
	}
	if s, err := ads.DecodePlcWString(got); err != nil || s != "hi" {
		t.Errorf("decode = %q, %v; want \"hi\"", s, err)
	}
}

func TestStringHelperEmpty(t *testing.T) {
	got := String(4, "")
	if len(got) != 5 {
		t.Errorf("String(4,\"\") len = %d, want 5", len(got))
	}
	for _, b := range got {
		if b != 0 {
			t.Errorf("String(4,\"\") = %v, want all zero", got)
			break
		}
	}
}

func TestStringHelperPanicsOnOverflow(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("String(2,\"hello\") should panic (content exceeds capacity)")
		}
	}()
	String(2, "hello")
}

func TestWStringHelperPanicsOnOverflow(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("WString(1,\"hi\") should panic (content exceeds capacity)")
		}
	}()
	WString(1, "hi")
}

func TestStringHelperPanicsOnNonLatin1(t *testing.T) {
	// STRING is Latin-1; a rune above U+00FF has no STRING representation.
	defer func() {
		if recover() == nil {
			t.Error("String(10,\"€\") should panic (rune above U+00FF)")
		}
	}()
	String(10, "€")
}

func TestWStringHelperUnicode(t *testing.T) {
	// WSTRING holds any Unicode; a BMP rune is one code unit.
	got := WString(4, "é中") // é + 中
	if len(got) != 10 {
		t.Errorf("WString(4,unicode) len = %d, want 10", len(got))
	}
	if s, err := ads.DecodePlcWString(got); err != nil || s != "é中" {
		t.Errorf("decode = %q, %v; want é中", s, err)
	}
}

func TestGetString(t *testing.T) {
	buf := String(10, "hello")
	got, err := GetString(buf)
	if err != nil || got != "hello" {
		t.Errorf("GetString = %q, %v; want \"hello\"", got, err)
	}
	// Round-trip the declaration helper through the getter.
	if s, err := GetString(WString(4, "hi")); err != nil {
		// WString buffer read as STRING stops at the first NUL word's low byte.
		t.Logf("GetString on WString buffer = %q, %v (expected: not meaningful)", s, err)
	}
}

func TestSetString(t *testing.T) {
	buf := String(10, "") // 11-byte zeroed buffer
	if err := SetString(buf, "hello"); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	got, err := GetString(buf)
	if err != nil || got != "hello" {
		t.Errorf("after SetString, GetString = %q, %v; want \"hello\"", got, err)
	}
	// Overflow is an error, not a panic, and leaves buf untouched on failure.
	small := String(2, "")
	if err := SetString(small, "hello"); err == nil {
		t.Error("SetString(small, \"hello\") should error (content exceeds buffer)")
	}
	// Non-Latin-1 is an error for STRING.
	if err := SetString(String(10, ""), "€"); err == nil {
		t.Error("SetString with rune above U+00FF should error")
	}
}

func TestGetWString(t *testing.T) {
	buf := WString(4, "hi")
	got, err := GetWString(buf)
	if err != nil || got != "hi" {
		t.Errorf("GetWString = %q, %v; want \"hi\"", got, err)
	}
}

func TestSetWString(t *testing.T) {
	buf := WString(4, "") // 10-byte zeroed buffer
	if err := SetWString(buf, "hi"); err != nil {
		t.Fatalf("SetWString: %v", err)
	}
	got, err := GetWString(buf)
	if err != nil || got != "hi" {
		t.Errorf("after SetWString, GetWString = %q, %v; want \"hi\"", got, err)
	}
	// Overflow is an error, not a panic.
	if err := SetWString(WString(1, ""), "hi"); err == nil {
		t.Error("SetWString(small, \"hi\") should error (content exceeds buffer)")
	}
	// An invalid (odd) buffer is an error.
	if err := SetWString([]byte{1, 2, 3}, "hi"); err == nil {
		t.Error("SetWString with odd-length buffer should error")
	}
}
