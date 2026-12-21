package ads

import (
	"bytes"
	"testing"
)

// goldenHeader is the 32-byte AoE header for:
//
//	target 192.168.0.2.1.1 port 851, source 192.168.0.1.1.1 port 30000,
//	cmdId READ (0x02), state request (0x04), length 12, error 0, invoke 42.
var goldenHeader = []byte{
	0xc0, 0xa8, 0x00, 0x02, 0x01, 0x01, // target NetId
	0x53, 0x03, // target port 851 (LE)
	0xc0, 0xa8, 0x00, 0x01, 0x01, 0x01, // source NetId
	0x30, 0x75, // source port 30000 (LE)
	0x02, 0x00, // cmdId 0x0002 (LE)
	0x04, 0x00, // state flags 0x0004 request (LE)
	0x0c, 0x00, 0x00, 0x00, // length 12 (LE)
	0x00, 0x00, 0x00, 0x00, // error code 0 (LE)
	0x2a, 0x00, 0x00, 0x00, // invoke id 42 (LE)
}

func goldenHeaderStruct() Header {
	return Header{
		TargetNetId: NetId{192, 168, 0, 2, 1, 1},
		TargetPort:  851,
		SourceNetId: NetId{192, 168, 0, 1, 1, 1},
		SourcePort:  30000,
		CmdId:       CmdRead,
		StateFlags:  StateFlagRequest,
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
	if len(got) != HeaderSize {
		t.Errorf("Encode() length = %d, want %d", len(got), HeaderSize)
	}
}

func TestHeaderDecodeGolden(t *testing.T) {
	h, err := DecodeHeader(goldenHeader)
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	want := goldenHeaderStruct()
	if h != want {
		t.Errorf("DecodeHeader = %+v, want %+v", h, want)
	}
}

func TestHeaderRoundTrip(t *testing.T) {
	h := Header{
		TargetNetId: NetId{10, 20, 30, 40, 1, 1},
		TargetPort:  801,
		SourceNetId: NetId{255, 254, 253, 252, 2, 2},
		SourcePort:  30127,
		CmdId:       CmdReadWrite,
		StateFlags:  StateFlagResponse,
		Length:      0xDEADBEEF,
		ErrorCode:   0x0710,
		InvokeId:    0xFFFFFFFF,
	}
	got, err := DecodeHeader(h.Encode())
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if got != h {
		t.Errorf("round trip = %+v, want %+v", got, h)
	}
}

func TestHeaderDecodeTooShort(t *testing.T) {
	for n := 0; n < HeaderSize; n++ {
		_, err := DecodeHeader(make([]byte, n))
		if err == nil {
			t.Errorf("DecodeHeader with %d bytes: want error", n)
		}
	}
	// Extra bytes beyond 32 are fine.
	_, err := DecodeHeader(append(goldenHeader, 0xFF))
	if err != nil {
		t.Errorf("DecodeHeader with extra bytes: %v", err)
	}
}

func TestTcpHeaderGolden(t *testing.T) {
	// payload 12 bytes → AoE header 32 + 12 = 44 = 0x2C.
	got := EncodeTcpHeader(12)
	want := []byte{0x00, 0x00, 0x2c, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Errorf("EncodeTcpHeader(12) = %x, want %x", got, want)
	}

	th, err := DecodeTcpHeader(want)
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
	th, err := DecodeTcpHeader(b)
	if err != nil {
		t.Fatalf("DecodeTcpHeader: %v", err)
	}
	if th.Length != 1 {
		t.Errorf("Length = %d, want 1", th.Length)
	}
}

func TestTcpHeaderDecodeTooShort(t *testing.T) {
	for n := 0; n < TcpHeaderSize; n++ {
		_, err := DecodeTcpHeader(make([]byte, n))
		if err == nil {
			t.Errorf("DecodeTcpHeader with %d bytes: want error", n)
		}
	}
}
