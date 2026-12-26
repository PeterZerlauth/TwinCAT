package ads

import (
	"fmt"
	"io"
)

// EncodeFrameSecure builds a TLS wire frame:
// AoE header + payload; no TcpHeader.
func EncodeFrameSecure(h Header, payload []byte) []byte {
	frame := make([]byte, HeaderSize+len(payload))
	copy(frame, h.Encode())
	copy(frame[HeaderSize:], payload)
	return frame
}

// DecodeFrameSecure reads one frame from a TLS
// connection: AoE header then payload.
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
