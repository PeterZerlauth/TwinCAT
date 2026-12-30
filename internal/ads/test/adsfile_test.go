package ads_test

import (
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// Round-trip: Parse(Encode(d)) preserves the entry.
func TestFileFindDataRoundTrip(t *testing.T) {
	d := ads.FileFindData{
		HFile:          9,
		FileAttributes: ads.FileAttributeDirectory,
		Name:           "sub dir",
	}
	got, err := ads.ParseFileFindData(ads.EncodeFileFindData(d))
	if err != nil {
		t.Fatalf("ParseFileFindData: %v", err)
	}
	if got != d {
		t.Errorf("round-trip mismatch\n want %+v\n got  %+v", d, got)
	}
}

// Exact bytes: the 322-byte image layout is pinned.
func TestEncodeFileFindDataBytes(t *testing.T) {
	b := ads.EncodeFileFindData(ads.FileFindData{
		HFile:          7,
		FileAttributes: 0x10,
		Name:           "x",
	})
	if len(b) != ads.FileFindDataSize {
		t.Fatalf("len = %d, want %d", len(b), ads.FileFindDataSize)
	}
	if got := binary.LittleEndian.Uint32(b[0:4]); got != 7 {
		t.Errorf("HFile = %d, want 7", got)
	}
	if got := binary.LittleEndian.Uint32(b[4:8]); got != 0x10 {
		t.Errorf("FileAttributes = %#x, want 0x10", got)
	}
	if b[48] != 'x' || b[49] != 0 {
		t.Errorf("name bytes = %q, %d", b[48], b[49])
	}
	for i := 8; i < 48; i++ {
		if b[i] != 0 {
			t.Fatalf("header gap byte %d = %d, want 0", i, b[i])
		}
	}
	for i := 48 + 260; i < len(b); i++ {
		if b[i] != 0 {
			t.Fatalf("tail byte %d = %d, want 0", i, b[i])
		}
	}
}

// Round-trip: the FRENAME NUL-pair format survives.
func TestNulPairRoundTrip(t *testing.T) {
	src, dst, err := ads.SplitNulPair(ads.EncodeNulPair("a/b", "c/d"))
	if err != nil {
		t.Fatalf("SplitNulPair: %v", err)
	}
	if src != "a/b" || dst != "c/d" {
		t.Errorf("got %q, %q; want a/b, c/d", src, dst)
	}
}

// Malformed NUL pairs error, never panic.
func TestSplitNulPairBad(t *testing.T) {
	bad := [][]byte{
		nil,
		[]byte("only"),
		[]byte("a\x00b"),
		[]byte("\x00b\x00"),
		[]byte("a\x00\x00"),
		[]byte("a\x00b\x00c\x00"),
		[]byte("a\x00b\x00\x00"),
	}
	for _, b := range bad {
		if _, _, err := ads.SplitNulPair(b); err == nil {
			t.Errorf("ads.SplitNulPair(%q): want error", b)
		}
	}
}
