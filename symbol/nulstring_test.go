package symbol

import (
	"bytes"
	"testing"
)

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

// TestParseNulStringKeepsEmbeddedNUL keeps NULs.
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
