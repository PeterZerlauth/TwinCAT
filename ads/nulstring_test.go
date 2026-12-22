package ads

import (
	"bytes"
	"testing"
)

func TestNulTrimmed(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{"terminates at first NUL", []byte("abc\x00def"), "abc"},
		{"no NUL keeps everything", []byte("abcdef"), "abcdef"},
		{"empty stays empty", []byte{}, ""},
		{"nil stays nil-ish", nil, ""},
		{"leading NUL yields empty", []byte("\x00abc"), ""},
		{"trailing NUL only", []byte("abc\x00"), "abc"},
		{"embedded NULs cut at first", []byte("a\x00b\x00c"), "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(nulTrimmed(tt.in)); got != tt.want {
				t.Errorf("nulTrimmed(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseNulString(t *testing.T) {
	b := []byte("name\x00remainder")
	s, rest, err := parseNulString(b, 4)
	if err != nil {
		t.Fatalf("parseNulString: %v", err)
	}
	if s != "name" {
		t.Errorf("string = %q, want %q", s, "name")
	}
	if !bytes.Equal(rest, []byte("remainder")) {
		t.Errorf("rest = %q, want %q", rest, "remainder")
	}

	// Zero length: empty string, NUL consumed.
	s, rest, err = parseNulString([]byte("\x00tail"), 0)
	if err != nil || s != "" || string(rest) != "tail" {
		t.Errorf("parseNulString empty = %q/%q/%v", s, rest, err)
	}

	// Length that does not fit (with its NUL) is corrupt.
	if _, _, err := parseNulString([]byte("ab"), 2); err == nil {
		t.Errorf("parseNulString overlong: want error")
	}
	if _, _, err := parseNulString([]byte("ab\x00"), 100); err == nil {
		t.Errorf("parseNulString overlong: want error")
	}
}

// TestParseNulStringKeepsEmbeddedNUL documents the length-delimited
// semantics: NUL bytes inside the declared length are preserved (C++
// parity); only the terminator after the declared length is consumed.
func TestParseNulStringKeepsEmbeddedNUL(t *testing.T) {
	s, rest, err := parseNulString([]byte("a\x00b\x00after"), 3)
	if err != nil {
		t.Fatalf("parseNulString: %v", err)
	}
	if s != "a\x00b" {
		t.Errorf("string = %q, want %q", s, "a\x00b")
	}
	if string(rest) != "after" {
		t.Errorf("rest = %q, want %q", rest, "after")
	}
}
