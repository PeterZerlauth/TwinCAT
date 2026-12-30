package ads_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// goldenHeader is the 32-byte golden AoE header.
var goldenHeader = []byte{
	0xc0, 0xa8, 0x00, 0x02, 0x01, 0x01, // target ads.NetId
	0x53, 0x03, // target port 851 (LE)
	0xc0, 0xa8, 0x00, 0x01, 0x01, 0x01, // source ads.NetId
	0x30, 0x75, // source port 30000 (LE)
	0x02, 0x00, // cmdId 0x0002 (LE)
	0x04, 0x00, // state flags 0x0004 request (LE)
	0x0c, 0x00, 0x00, 0x00, // length 12 (LE)
	0x00, 0x00, 0x00, 0x00, // error code 0 (LE)
	0x2a, 0x00, 0x00, 0x00, // invoke id 42 (LE)
}

func goldenHeaderStruct() ads.Header {
	return ads.Header{
		TargetNetId: ads.NetId{192, 168, 0, 2, 1, 1},
		TargetPort:  851,
		SourceNetId: ads.NetId{192, 168, 0, 1, 1, 1},
		SourcePort:  30000,
		CmdId:       ads.CmdRead,
		StateFlags:  ads.StateFlagRequest,
		Length:      12,
		ErrorCode:   0,
		InvokeId:    42,
	}
}

func TestHeaderEncodeGolden(t *testing.T) {
	got := goldenHeaderStruct().Encode()
	if !bytes.Equal(got, goldenHeader) {
		t.Errorf("Encode() =\n %x\nwant\n %x", got, goldenHeader)
	}
	if len(got) != ads.HeaderSize {
		t.Errorf("Encode() length = %d, want %d", len(got), ads.HeaderSize)
	}
}

func TestHeaderDecodeGolden(t *testing.T) {
	h, err := ads.DecodeHeader(goldenHeader)
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	want := goldenHeaderStruct()
	if h != want {
		t.Errorf("ads.DecodeHeader = %+v, want %+v", h, want)
	}
}

func TestHeaderRoundTrip(t *testing.T) {
	h := ads.Header{
		TargetNetId: ads.NetId{10, 20, 30, 40, 1, 1},
		TargetPort:  801,
		SourceNetId: ads.NetId{255, 254, 253, 252, 2, 2},
		SourcePort:  30127,
		CmdId:       ads.CmdReadWrite,
		StateFlags:  ads.StateFlagResponse,
		Length:      0xDEADBEEF,
		ErrorCode:   0x0710,
		InvokeId:    0xFFFFFFFF,
	}
	got, err := ads.DecodeHeader(h.Encode())
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if got != h {
		t.Errorf("round trip = %+v, want %+v", got, h)
	}
}

func TestHeaderDecodeTooShort(t *testing.T) {
	for n := 0; n < ads.HeaderSize; n++ {
		_, err := ads.DecodeHeader(make([]byte, n))
		if err == nil {
			t.Errorf("ads.DecodeHeader with %d bytes: want error", n)
		}
	}
	// Extra bytes beyond 32 are fine.
	_, err := ads.DecodeHeader(append(goldenHeader, 0xFF))
	if err != nil {
		t.Errorf("ads.DecodeHeader with extra bytes: %v", err)
	}
}

func TestTcpHeaderGolden(t *testing.T) {
	// payload 12 bytes → AoE header 32 + 12 = 44 = 0x2C.
	got := ads.EncodeTcpHeader(12)
	want := []byte{0x00, 0x00, 0x2c, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Errorf("ads.EncodeTcpHeader(12) = %x, want %x", got, want)
	}

	th, err := ads.DecodeTcpHeader(want)
	if err != nil {
		t.Fatalf("DecodeTcpHeader: %v", err)
	}
	if th.Length != 44 {
		t.Errorf("Length = %d, want 44", th.Length)
	}
	if th.Reserved != 0 {
		t.Errorf("Reserved = %d, want 0", th.Reserved)
	}
}

func TestTcpHeaderDecodeIgnoresReserved(t *testing.T) {
	b := []byte{0xAB, 0xCD, 0x01, 0x00, 0x00, 0x00}
	th, err := ads.DecodeTcpHeader(b)
	if err != nil {
		t.Fatalf("DecodeTcpHeader: %v", err)
	}
	if th.Length != 1 {
		t.Errorf("Length = %d, want 1", th.Length)
	}
}

func TestTcpHeaderDecodeTooShort(t *testing.T) {
	for n := 0; n < ads.TcpHeaderSize; n++ {
		_, err := ads.DecodeTcpHeader(make([]byte, n))
		if err == nil {
			t.Errorf("ads.DecodeTcpHeader with %d bytes: want error", n)
		}
	}
}
