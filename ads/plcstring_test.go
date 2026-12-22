package ads

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestEncodePlcString(t *testing.T) {
	for _, tc := range []struct {
		name    string
		s       string
		size    int
		want    []byte
		wantErr string // "" = expect success
	}{
		{"plain", "hello", 6, []byte{'h', 'e', 'l', 'l', 'o', 0}, ""},
		{"exact fit", "abc", 4, []byte{'a', 'b', 'c', 0}, ""},
		{"zero padding", "a", 5, []byte{'a', 0, 0, 0, 0}, ""},
		{"empty string", "", 1, []byte{0}, ""},
		{"latin-1 high byte", "café", 6, []byte{'c', 'a', 'f', 0xE9, 0, 0}, ""},
		{"too long", "abcd", 4, nil, "needs 5 bytes, buffer holds 4"},
		{"size zero", "a", 0, nil, "too small"},
		{"rune above latin-1", "hello →", 12, nil, "use WSTRING"},
		{"invalid utf-8", string([]byte{'a', 0xFF, 'b'}), 4, nil, "invalid UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EncodePlcString(tc.s, tc.size)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("EncodePlcString(%q, %d) = %v, nil; want error containing %q", tc.s, tc.size, got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("EncodePlcString(%q, %d) error = %q, want it to contain %q", tc.s, tc.size, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("EncodePlcString(%q, %d): %v", tc.s, tc.size, err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Errorf("EncodePlcString(%q, %d) = %v, want %v", tc.s, tc.size, got, tc.want)
			}
		})
	}
}

func TestDecodePlcString(t *testing.T) {
	for _, tc := range []struct {
		name    string
		b       []byte
		want    string
		wantErr string
	}{
		{"nul terminated", []byte{'h', 'e', 'l', 'l', 'o', 0, 0, 0}, "hello", ""},
		{"nul at start", []byte{0, 'a', 'b'}, "", ""},
		{"unterminated reads whole", []byte{'a', 'b', 'c'}, "abc", ""},
		{"latin-1 high byte", []byte{'c', 'a', 'f', 0xE9, 0}, "café", ""},
		{"empty", nil, "", "empty buffer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodePlcString(tc.b)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("DecodePlcString(%v) = %q, nil; want error containing %q", tc.b, got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("DecodePlcString(%v) error = %q, want it to contain %q", tc.b, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("DecodePlcString(%v): %v", tc.b, err)
			}
			if got != tc.want {
				t.Errorf("DecodePlcString(%v) = %q, want %q", tc.b, got, tc.want)
			}
		})
	}
}

func TestEncodePlcWString(t *testing.T) {
	for _, tc := range []struct {
		name    string
		s       string
		size    int
		want    []byte
		wantErr string
	}{
		{"plain", "hello", 12, []byte{'h', 0, 'e', 0, 'l', 0, 'l', 0, 'o', 0, 0, 0}, ""},
		{"exact fit", "abc", 8, []byte{'a', 0, 'b', 0, 'c', 0, 0, 0}, ""},
		{"empty string", "", 2, []byte{0, 0}, ""},
		{"latin-1 high byte", "café", 12, []byte{'c', 0, 'a', 0, 'f', 0, 0xE9, 0, 0, 0, 0, 0}, ""},
		{"astral surrogate pair", "\U0001F600", 6, []byte{0x3D, 0xD8, 0x00, 0xDE, 0x00, 0x00}, ""},
		{"too long", "hello!", 12, nil, "needs 14 bytes, buffer holds 12"},
		{"odd size", "a", 5, nil, "even size"},
		{"size one", "a", 1, nil, "even size"},
		{"size zero", "", 0, nil, "even size"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EncodePlcWString(tc.s, tc.size)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("EncodePlcWString(%q, %d) = %v, nil; want error containing %q", tc.s, tc.size, got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("EncodePlcWString(%q, %d) error = %q, want it to contain %q", tc.s, tc.size, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("EncodePlcWString(%q, %d): %v", tc.s, tc.size, err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Errorf("EncodePlcWString(%q, %d) = %v, want %v", tc.s, tc.size, got, tc.want)
			}
		})
	}
}

func TestDecodePlcWString(t *testing.T) {
	for _, tc := range []struct {
		name    string
		b       []byte
		want    string
		wantErr string
	}{
		{"nul terminated", []byte{'h', 0, 'e', 0, 0, 0, 0, 0}, "he", ""},
		{"nul at start", []byte{0, 0, 'a', 0}, "", ""},
		{"unterminated reads whole", []byte{'a', 0, 'b', 0}, "ab", ""},
		{"astral surrogate pair", []byte{0x3D, 0xD8, 0x00, 0xDE, 0x00, 0x00}, "\U0001F600", ""},
		{"unpaired surrogate", []byte{0x00, 0xD8, 0x00, 0x00}, "\uFFFD", ""},
		{"empty", nil, "", "empty buffer"},
		{"odd length", []byte{'a', 0, 'b'}, "", "odd buffer length"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodePlcWString(tc.b)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("DecodePlcWString(%v) = %q, nil; want error containing %q", tc.b, got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("DecodePlcWString(%v) error = %q, want it to contain %q", tc.b, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("DecodePlcWString(%v): %v", tc.b, err)
			}
			if got != tc.want {
				t.Errorf("DecodePlcWString(%v) = %q, want %q", tc.b, got, tc.want)
			}
		})
	}
}

func TestPlcStringRoundTrips(t *testing.T) {
	// STRING is Latin-1: round-trip the strings it can carry.
	for _, s := range []string{"", "a", "hello world", "café", "Ünïcödé"} {
		t.Run("string/"+s, func(t *testing.T) {
			size := len(s) + 1 // exact-fit STRING buffer
			enc, err := EncodePlcString(s, size)
			if err != nil {
				t.Fatalf("EncodePlcString(%q, %d): %v", s, size, err)
			}
			got, err := DecodePlcString(enc)
			if err != nil {
				t.Fatalf("DecodePlcString: %v", err)
			}
			if got != s {
				t.Errorf("STRING round trip = %q, want %q", got, s)
			}
		})
	}
	// WSTRING carries full Unicode, including astral code points.
	for _, s := range []string{"", "a", "hello world", "café", "Ünïcödé", "\U0001F600 grins"} {
		t.Run("wstring/"+s, func(t *testing.T) {
			// The buffer must hold the UTF-16 code units of s plus the
			// NUL word: 2*(units+1) bytes.
			enc, err := EncodePlcWString(s, 2*(len(utf16.Encode([]rune(s)))+1))
			if err != nil {
				t.Fatalf("EncodePlcWString(%q): %v", s, err)
			}
			got, err := DecodePlcWString(enc)
			if err != nil {
				t.Fatalf("DecodePlcWString: %v", err)
			}
			if got != s {
				t.Errorf("WSTRING round trip = %q, want %q", got, s)
			}
		})
	}
}
