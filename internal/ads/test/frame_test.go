package ads_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

func TestEncodeFrameLayout(t *testing.T) {
	h := goldenHeaderStruct() // Length=12, invoke 42
	payload := make([]byte, 12)
	payload[0] = 0xAA

	frame := ads.EncodeFrame(h, payload)

	if len(frame) != ads.TcpHeaderSize+ads.HeaderSize+12 {
		t.Fatalf("frame length = %d, want %d", len(frame), ads.TcpHeaderSize+ads.HeaderSize+12)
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

	gotHeader, gotPayload, err := ads.DecodeFrame(bytes.NewReader(ads.EncodeFrame(h, payload)))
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

		gotHeader, gotPayload, err := ads.DecodeFrame(bytes.NewReader(ads.EncodeFrame(h, payload)))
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

// ads.DecodeFrame skips a frame whose AoE length lies.
// The next good frame is returned.
func TestDecodeFrameSkipsMismatchedAoELength(t *testing.T) {
	bad := goldenHeaderStruct()
	bad.Length = 999 // lies about the payload length
	badFrame := ads.EncodeFrame(bad, make([]byte, 4))

	good := goldenHeaderStruct()
	good.InvokeId = 43
	goodPayload := []byte{9, 9, 9, 9}
	good.Length = uint32(len(goodPayload))
	goodFrame := ads.EncodeFrame(good, goodPayload)

	h, payload, err := ads.DecodeFrame(bytes.NewReader(append(badFrame, goodFrame...)))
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

// TestDecodeFrameSkipsShortFrame skips short frames.
func TestDecodeFrameSkipsShortFrame(t *testing.T) {
	// Declared length 10 (< 32): skipped.
	short := make([]byte, 0, 16)
	short = append(short, 0x00, 0x00, 0x0a, 0x00, 0x00, 0x00)
	short = append(short, bytes.Repeat([]byte{0xEE}, 10)...)

	good := goldenHeaderStruct()
	good.InvokeId = 44
	good.Length = 2
	goodFrame := ads.EncodeFrame(good, []byte{7, 7})

	h, payload, err := ads.DecodeFrame(bytes.NewReader(append(short, goodFrame...)))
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
	frame := ads.EncodeFrame(goldenHeaderStruct(), make([]byte, 12))
	for n := 0; n < len(frame); n++ {
		_, _, err := ads.DecodeFrame(bytes.NewReader(frame[:n]))
		if err == nil {
			t.Errorf("truncated at %d bytes: want error", n)
		}
	}
}

func TestDecodeFrameEmptyReader(t *testing.T) {
	_, _, err := ads.DecodeFrame(bytes.NewReader(nil))
	if err == nil {
		t.Errorf("empty reader: want error")
	}
}

// ads.DecodeFrame rejects payloads over ads.MaxFrameSize.
func TestDecodeFrameRejectsOversizedFrame(t *testing.T) {
	b := ads.EncodeTcpHeader(ads.MaxFrameSize + 1)
	b = append(b, goldenHeader...)

	_, _, err := ads.DecodeFrame(bytes.NewReader(b))
	if !errors.Is(err, ads.ErrFrameTooLarge) {
		t.Errorf("ads.DecodeFrame = %v, want ads.ErrFrameTooLarge", err)
	}
}

// ads.DecodeFrame accepts exactly ads.MaxFrameSize, not more.
func TestDecodeFrameMaxSizeAccepted(t *testing.T) {
	h := goldenHeaderStruct()
	h.Length = ads.MaxFrameSize
	b := ads.EncodeTcpHeader(int(h.Length))
	b = append(b, h.Encode()...)
	b = append(b, bytes.Repeat([]byte{0x5A}, 16)...) // partial payload, then EOF

	_, _, err := ads.DecodeFrame(bytes.NewReader(b))
	if errors.Is(err, ads.ErrFrameTooLarge) {
		t.Errorf("ads.DecodeFrame = %v, want a short-read error, not ads.ErrFrameTooLarge", err)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("ads.DecodeFrame = %v, want io.ErrUnexpectedEOF", err)
	}
}
