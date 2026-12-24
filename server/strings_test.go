package server

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The String/WString setup helpers must produce exactly the buffers the
// ads PLC-string codecs produce for the same capacity, round-trip through
// the decoders, and panic on a capacity/content mismatch.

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
	String(10, "\u20ac")
}

func TestWStringHelperUnicode(t *testing.T) {
	// WSTRING holds any Unicode; a BMP rune is one code unit.
	got := WString(4, "\u00e9\u4e2d") // é + 中
	if len(got) != 10 {
		t.Errorf("WString(4,unicode) len = %d, want 10", len(got))
	}
	if s, err := ads.DecodePlcWString(got); err != nil || s != "\u00e9\u4e2d" {
		t.Errorf("decode = %q, %v; want é中", s, err)
	}
}
