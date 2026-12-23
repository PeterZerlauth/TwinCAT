package ads

import (
	"bytes"
	"errors"
	"testing"
)

// TestEncodeFrameSecureRoundTrip verifies that a secure (headerless) frame
// survives an encode/decode cycle and that the frame carries NO 6-byte
// TcpHeader (length is exactly HeaderSize + payload).
func TestEncodeFrameSecureRoundTrip(t *testing.T) {
	payload := []byte("hello secure ads payload")
	h := Header{
		TargetNetId: NetId{192, 168, 1, 10, 1, 1},
		TargetPort:  30000,
		SourceNetId: NetId{192, 168, 1, 10, 2, 1},
		SourcePort:  851,
		CmdId:       0xF005, // arbitrary data command
		StateFlags:  StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    42,
	}

	frame := EncodeFrameSecure(h, payload)
	if len(frame) != HeaderSize+len(payload) {
		t.Fatalf("frame length = %d, want %d (no TcpHeader)", len(frame), HeaderSize+len(payload))
	}

	gotHdr, gotPayload, err := DecodeFrameSecure(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("DecodeFrameSecure: %v", err)
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Errorf("payload = %q, want %q", gotPayload, payload)
	}
	if gotHdr.Length != h.Length {
		t.Errorf("header Length = %d, want %d", gotHdr.Length, h.Length)
	}
	if gotHdr.CmdId != h.CmdId {
		t.Errorf("header CmdId = %#x, want %#x", gotHdr.CmdId, h.CmdId)
	}
	if gotHdr.InvokeId != h.InvokeId {
		t.Errorf("header InvokeId = %d, want %d", gotHdr.InvokeId, h.InvokeId)
	}
	if gotHdr.TargetNetId != h.TargetNetId || gotHdr.SourceNetId != h.SourceNetId {
		t.Errorf("header NetIds = %v/%v, want %v/%v",
			gotHdr.TargetNetId, gotHdr.SourceNetId, h.TargetNetId, h.SourceNetId)
	}
}

// TestDecodeFrameSecureTooLarge verifies that a frame declaring a payload
// larger than MaxFrameSize is rejected with ErrFrameTooLarge without
// allocating the oversized payload.
func TestDecodeFrameSecureTooLarge(t *testing.T) {
	h := Header{
		Length: MaxFrameSize + 1,
		CmdId:  0xF005,
	}
	// Only the header is needed: DecodeFrameSecure rejects before reading
	// the payload, so an empty reader still triggers the guard.
	_, _, err := DecodeFrameSecure(bytes.NewReader(h.Encode()))
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("err = %v, want ErrFrameTooLarge", err)
	}
}

// TestDecodeFrameSecureShortRead verifies that a frame whose payload is
// truncated returns a read error rather than panicking or short-reading.
func TestDecodeFrameSecureShortRead(t *testing.T) {
	payload := []byte("truncated payload data that will not fully arrive")
	h := Header{
		Length: uint32(len(payload)),
		CmdId:  0xF005,
	}
	frame := EncodeFrameSecure(h, payload)
	truncated := frame[:HeaderSize+2] // drop most of the payload
	_, _, err := DecodeFrameSecure(bytes.NewReader(truncated))
	if err == nil {
		t.Error("expected error on truncated frame, got nil")
	}
}

// TestDecodeFrameSecureEmptyPayload verifies a zero-length payload decodes
// cleanly (header only).
func TestDecodeFrameSecureEmptyPayload(t *testing.T) {
	h := Header{
		Length:   0,
		CmdId:    0xF005,
		InvokeId: 7,
	}
	frame := EncodeFrameSecure(h, nil)
	gotHdr, gotPayload, err := DecodeFrameSecure(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("DecodeFrameSecure: %v", err)
	}
	if len(gotPayload) != 0 {
		t.Errorf("payload length = %d, want 0", len(gotPayload))
	}
	if gotHdr.InvokeId != 7 {
		t.Errorf("header InvokeId = %d, want 7", gotHdr.InvokeId)
	}
}
