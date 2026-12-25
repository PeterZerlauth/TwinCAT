package ads

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxFrameSize is the largest payload (bytes after the 32-byte AoE header)
// DecodeFrame accepts in a single frame. Frames declaring more are rejected
// with ErrFrameTooLarge instead of being allocated, so a malformed or
// malicious length header cannot drive the process out of memory. 10 MiB is
// far above anything this stack exchanges (symbol reads/writes, state,
// device info, symbol uploads of small-to-medium projects).
const MaxFrameSize = 10 << 20 // 10 MiB

// ErrFrameTooLarge is returned when a frame's declared length exceeds
// MaxFrameSize.
var ErrFrameTooLarge = errors.New("ads: frame length exceeds MaxFrameSize")

// Frame is one decoded AoE frame: the AoE header plus its payload.
// DecodeFrame returns the two halves separately; Frame bundles them for
// callers that pass decoded frames around (the client's response waiters
// receive them this way).
type Frame struct {
	Header  Header
	Payload []byte
}

// EncodeFrame builds one complete wire frame:
//
//	[TcpHeader 6B][AoEHeader 32B][payload]
//
// with TcpHeader.Length = 32 + len(payload) and AoEHeader.Length =
// len(payload). The caller must keep Header.Length in sync with payload
// (EncodeFrame does not rewrite it).
func EncodeFrame(h Header, payload []byte) []byte {
	frame := make([]byte, TcpHeaderSize+HeaderSize+len(payload))
	binary.LittleEndian.PutUint32(frame[2:6], uint32(HeaderSize+len(payload)))
	copy(frame[TcpHeaderSize:], h.Encode())
	copy(frame[TcpHeaderSize+HeaderSize:], payload)
	return frame
}

// DecodeFrame reads exactly one frame from r, mirroring the C++
// AmsSocket::ReadHeader resync behaviour:
//
//   - a frame whose declared length exceeds MaxFrameSize is rejected with
//     ErrFrameTooLarge (no allocation, no skip);
//   - a frame too short to hold the 32-byte AoE header is skipped entirely;
//   - a frame whose AoE length disagrees with the TCP framing length is
//     skipped entirely;
//
// in both cases the reader resyncs on the next bytes and keeps going. Any
// read error on a well-formed frame is returned to the caller.
func DecodeFrame(r io.Reader) (Header, []byte, error) {
	for {
		var tcpBuf [TcpHeaderSize]byte
		if _, err := io.ReadFull(r, tcpBuf[:]); err != nil {
			return Header{}, nil, err
		}
		tcpLen := binary.LittleEndian.Uint32(tcpBuf[2:6])

		if tcpLen > HeaderSize+MaxFrameSize {
			// Refuse before allocating or skipping: a huge declared
			// length is malformed or hostile, not a frame to resync on.
			return Header{}, nil, fmt.Errorf("%w: %d bytes (max %d)",
				ErrFrameTooLarge, tcpLen, HeaderSize+MaxFrameSize)
		}

		if tcpLen < HeaderSize {
			// Too short to be an AoE frame: skip and resync.
			if err := skipBytes(r, tcpLen); err != nil {
				return Header{}, nil, err
			}
			continue
		}

		hdrBuf := make([]byte, HeaderSize)
		if _, err := io.ReadFull(r, hdrBuf); err != nil {
			return Header{}, nil, err
		}
		h, err := DecodeHeader(hdrBuf)
		if err != nil {
			return Header{}, nil, err
		}

		payloadLen := int(tcpLen) - HeaderSize
		if uint32(payloadLen) != h.Length {
			// AoE length does not match the frame: skip and resync.
			if err := skipBytes(r, uint32(payloadLen)); err != nil {
				return Header{}, nil, err
			}
			continue
		}

		payload := make([]byte, payloadLen)
		if _, err := io.ReadFull(r, payload); err != nil {
			return Header{}, nil, err
		}
		return h, payload, nil
	}
}

// skipBytes discards n bytes from r.
func skipBytes(r io.Reader, n uint32) error {
	_, err := io.CopyN(io.Discard, r, int64(n))
	return err
}
