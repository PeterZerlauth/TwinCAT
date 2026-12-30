package ads

import (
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
