package ads

import (
	"fmt"
	"io"
)

// EncodeFrameSecure builds one complete wire frame for a TLS (Secure ADS)
// connection. Unlike EncodeFrame there is NO 6-byte TcpHeader: over TLS the
// transport framing is redundant, so a secure frame is just the 32-byte AoE
// header followed by the payload:
//
//	[AoEHeader 32B][payload]
//
// The caller must keep Header.Length in sync with payload (EncodeFrameSecure
// does not rewrite it), exactly like EncodeFrame. AoEHeader.Length carries the
// payload length, so DecodeFrameSecure uses it as the payload size directly.
func EncodeFrameSecure(h Header, payload []byte) []byte {
	frame := make([]byte, HeaderSize+len(payload))
	copy(frame, h.Encode())
	copy(frame[HeaderSize:], payload)
	return frame
}

// DecodeFrameSecure reads exactly one frame from a TLS (Secure ADS)
// connection: the 32-byte AoE header directly (no TcpHeader), then the
// payload. A frame whose declared length exceeds MaxFrameSize is rejected
// with ErrFrameTooLarge (no allocation, mirroring DecodeFrame's guard). Any
// read error on a well-formed frame is returned to the caller.
func DecodeFrameSecure(r io.Reader) (Header, []byte, error) {
	hdrBuf := make([]byte, HeaderSize)
	if _, err := io.ReadFull(r, hdrBuf); err != nil {
		return Header{}, nil, err
	}
	h, err := DecodeHeader(hdrBuf)
	if err != nil {
		return Header{}, nil, err
	}
	if h.Length > MaxFrameSize {
		return Header{}, nil, fmt.Errorf("%w: %d bytes (max %d)",
			ErrFrameTooLarge, h.Length, MaxFrameSize)
	}
	payload := make([]byte, h.Length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return Header{}, nil, err
	}
	return h, payload, nil
}
