package ads

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestEncodeFrameLayout(t *testing.T) {
	h := goldenHeaderStruct() // Length=12, invoke 42
	payload := make([]byte, 12)
	payload[0] = 0xAA

	frame := EncodeFrame(h, payload)

	if len(frame) != TcpHeaderSize+HeaderSize+12 {
		t.Fatalf("frame length = %d, want %d", len(frame), TcpHeaderSize+HeaderSize+12)
	}
	// TcpHeader: reserved 0, length 44.
	if frame[0] != 0 || frame[1] != 0 {
		t.Errorf("tcp reserved = %x %x, want 00 00", frame[0], frame[1])
	}
	if frame[2] != 0x2c || frame[3] != 0 || frame[4] != 0 || frame[5] != 0 {
		t.Errorf("tcp length = %x, want 2c 00 00 00", frame[2:6])
	}
	if !bytes.Equal(frame[6:38], goldenHeader) {
		t.Errorf("AoE header mismatch")
	}
	if !bytes.Equal(frame[38:], payload) {
		t.Errorf("payload mismatch")
	}
}

func TestFrameRoundTrip(t *testing.T) {
	h := goldenHeaderStruct()
	payload := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}

	gotHeader, gotPayload, err := DecodeFrame(bytes.NewReader(EncodeFrame(h, payload)))
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if gotHeader != h {
		t.Errorf("header = %+v, want %+v", gotHeader, h)
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Errorf("payload = %x, want %x", gotPayload, payload)
	}
}

func TestFramePayloadBoundaries(t *testing.T) {
	for _, payloadLen := range []int{0, 1, 2, 255, 4096} {
		h := goldenHeaderStruct()
		h.Length = uint32(payloadLen)
		payload := bytes.Repeat([]byte{0x5A}, payloadLen)

		gotHeader, gotPayload, err := DecodeFrame(bytes.NewReader(EncodeFrame(h, payload)))
		if err != nil {
			t.Fatalf("payloadLen %d: DecodeFrame: %v", payloadLen, err)
		}
		if gotHeader.Length != uint32(payloadLen) {
			t.Errorf("payloadLen %d: header length = %d", payloadLen, gotHeader.Length)
		}
		if len(gotPayload) != payloadLen {
			t.Errorf("payloadLen %d: got %d bytes", payloadLen, len(gotPayload))
		}
	}
}

// TestDecodeFrameSkipsMismatchedAoELength concatenates a frame whose AoE
// length disagrees with the TCP framing length followed by a good frame;
// the reader must skip the bad one and return the good one.
func TestDecodeFrameSkipsMismatchedAoELength(t *testing.T) {
	bad := goldenHeaderStruct()
	bad.Length = 999 // lies about the payload length
	badFrame := EncodeFrame(bad, make([]byte, 4))

	good := goldenHeaderStruct()
	good.InvokeId = 43
	goodPayload := []byte{9, 9, 9, 9}
	good.Length = uint32(len(goodPayload))
	goodFrame := EncodeFrame(good, goodPayload)

	h, payload, err := DecodeFrame(bytes.NewReader(append(badFrame, goodFrame...)))
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if h.InvokeId != 43 {
		t.Errorf("invoke id = %d, want 43 (second frame)", h.InvokeId)
	}
	if !bytes.Equal(payload, goodPayload) {
		t.Errorf("payload = %x, want %x", payload, goodPayload)
	}
}

// TestDecodeFrameSkipsShortFrame feeds a frame too short to hold the AoE
// header, followed by a good frame.
func TestDecodeFrameSkipsShortFrame(t *testing.T) {
	// Declared length 10 (< 32): skip it, then parse the good frame.
	short := []byte{0x00, 0x00, 0x0a, 0x00, 0x00, 0x00}
	short = append(short, bytes.Repeat([]byte{0xEE}, 10)...)

	good := goldenHeaderStruct()
	good.InvokeId = 44
	good.Length = 2
	goodFrame := EncodeFrame(good, []byte{7, 7})

	h, payload, err := DecodeFrame(bytes.NewReader(append(short, goodFrame...)))
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if h.InvokeId != 44 {
		t.Errorf("invoke id = %d, want 44", h.InvokeId)
	}
	if !bytes.Equal(payload, []byte{7, 7}) {
		t.Errorf("payload = %x", payload)
	}
}

func TestDecodeFrameTruncated(t *testing.T) {
	frame := EncodeFrame(goldenHeaderStruct(), make([]byte, 12))
	for n := 0; n < len(frame); n++ {
		_, _, err := DecodeFrame(bytes.NewReader(frame[:n]))
		if err == nil {
			t.Errorf("truncated at %d bytes: want error", n)
		}
	}
}

func TestDecodeFrameEmptyReader(t *testing.T) {
	_, _, err := DecodeFrame(bytes.NewReader(nil))
	if err == nil {
		t.Errorf("empty reader: want error")
	}
}

// TestDecodeFrameRejectsOversizedFrame feeds a frame whose TCP framing
// length declares more than MaxFrameSize payload bytes. The decoder must
// reject it with ErrFrameTooLarge before allocating or skipping anything —
// the stream here is empty apart from the headers, so any skip would fail.
func TestDecodeFrameRejectsOversizedFrame(t *testing.T) {
	b := EncodeTcpHeader(MaxFrameSize + 1)
	b = append(b, goldenHeader...)

	_, _, err := DecodeFrame(bytes.NewReader(b))
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("DecodeFrame = %v, want ErrFrameTooLarge", err)
	}
}

// TestDecodeFrameMaxSizeAccepted checks the boundary: a frame declaring
// exactly MaxFrameSize payload bytes passes the size gate and reaches the
// payload read. The stream is truncated, so the decode then fails on the
// short read — but never with ErrFrameTooLarge.
func TestDecodeFrameMaxSizeAccepted(t *testing.T) {
	h := goldenHeaderStruct()
	h.Length = MaxFrameSize
	b := EncodeTcpHeader(int(h.Length))
	b = append(b, h.Encode()...)
	b = append(b, bytes.Repeat([]byte{0x5A}, 16)...) // partial payload, then EOF

	_, _, err := DecodeFrame(bytes.NewReader(b))
	if errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("DecodeFrame = %v, want a short-read error, not ErrFrameTooLarge", err)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("DecodeFrame = %v, want io.ErrUnexpectedEOF", err)
	}
}
