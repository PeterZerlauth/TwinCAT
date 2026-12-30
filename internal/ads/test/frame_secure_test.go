package ads_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestEncodeFrameSecureRoundTrip: no ads.TcpHeader.
func TestEncodeFrameSecureRoundTrip(t *testing.T) {
	payload := []byte("hello secure ads payload")
	h := ads.Header{
		TargetNetId: ads.NetId{192, 168, 1, 10, 1, 1},
		TargetPort:  30000,
		SourceNetId: ads.NetId{192, 168, 1, 10, 2, 1},
		SourcePort:  851,
		CmdId:       0xF005, // arbitrary data command
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    42,
	}

	frame := ads.EncodeFrameSecure(h, payload)
	if len(frame) != ads.HeaderSize+len(payload) {
		t.Fatalf("frame length = %d, want %d (no ads.TcpHeader)", len(frame), ads.HeaderSize+len(payload))
	}

	gotHdr, gotPayload, err := ads.DecodeFrameSecure(bytes.NewReader(frame))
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

// TestDecodeFrameSecureTooLarge: ads.ErrFrameTooLarge.
func TestDecodeFrameSecureTooLarge(t *testing.T) {
	h := ads.Header{
		Length: ads.MaxFrameSize + 1,
		CmdId:  0xF005,
	}
	// The size guard fires before any payload read.
	_, _, err := ads.DecodeFrameSecure(bytes.NewReader(h.Encode()))
	if !errors.Is(err, ads.ErrFrameTooLarge) {
		t.Errorf("err = %v, want ads.ErrFrameTooLarge", err)
	}
}

// TestDecodeFrameSecureShortRead: errors, no panic.
func TestDecodeFrameSecureShortRead(t *testing.T) {
	payload := []byte("truncated payload data that will not fully arrive")
	h := ads.Header{
		Length: uint32(len(payload)),
		CmdId:  0xF005,
	}
	frame := ads.EncodeFrameSecure(h, payload)
	truncated := frame[:ads.HeaderSize+2] // drop most of the payload
	_, _, err := ads.DecodeFrameSecure(bytes.NewReader(truncated))
	if err == nil {
		t.Error("expected error on truncated frame, got nil")
	}
}

// TestDecodeFrameSecureEmptyPayload: zero length OK.
func TestDecodeFrameSecureEmptyPayload(t *testing.T) {
	h := ads.Header{
		Length:   0,
		CmdId:    0xF005,
		InvokeId: 7,
	}
	frame := ads.EncodeFrameSecure(h, nil)
	gotHdr, gotPayload, err := ads.DecodeFrameSecure(bytes.NewReader(frame))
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
