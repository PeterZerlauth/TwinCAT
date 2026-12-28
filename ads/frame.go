package ads

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxFrameSize is the largest payload size accepted.
// Larger frames are rejected before allocation.
const MaxFrameSize = 10 << 20 // 10 MiB

// ErrFrameTooLarge: frame length over MaxFrameSize.
var ErrFrameTooLarge = errors.New("ads: frame length exceeds MaxFrameSize")

// EncodeFrame builds one complete wire frame.
// Caller keeps Header.Length in sync with payload.
func EncodeFrame(h Header, payload []byte) []byte {
	return EncodeFrameSplit(h, payload, nil)
}

// EncodeFrameSplit encodes a frame with the payload
// split in two, using one allocation and one copy.
func EncodeFrameSplit(h Header, pre, data []byte) []byte {
	frame := make([]byte, TcpHeaderSize+HeaderSize+len(pre)+len(data))
	binary.LittleEndian.PutUint32(frame[2:6], uint32(HeaderSize+len(pre)+len(data)))
	copy(frame[TcpHeaderSize:], h.Encode())
	n := TcpHeaderSize + HeaderSize
	n += copy(frame[n:], pre)
	copy(frame[n:], data)
	return frame
}

// DecodeFrame reads one frame; bad frames are skipped.
// Over-size lengths are rejected, never allocated.
func DecodeFrame(r io.Reader) (Header, []byte, error) {
	h, payloadLen, err := ReadFrameHeader(r)
	if err != nil {
		return Header{}, nil, err
	}
	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return Header{}, nil, err
	}
	return h, payload, nil
}

// ReadFrameHeader reads a frame's headers and returns
// its payload length; the payload is left unread.
func ReadFrameHeader(r io.Reader) (Header, int, error) {
	for {
		var tcpBuf [TcpHeaderSize]byte
		if _, err := io.ReadFull(r, tcpBuf[:]); err != nil {
			return Header{}, 0, err
		}
		tcpLen := binary.LittleEndian.Uint32(tcpBuf[2:6])

		if tcpLen > HeaderSize+MaxFrameSize {
			// Refuse instead of skipping: a huge length is
			// malformed, not a frame to resync on.
			return Header{}, 0, fmt.Errorf("%w: %d bytes (max %d)",
				ErrFrameTooLarge, tcpLen, HeaderSize+MaxFrameSize)
		}

		if tcpLen < HeaderSize {
			// Too short to be an AoE frame: skip and resync.
			if err := skipBytes(r, tcpLen); err != nil {
				return Header{}, 0, err
			}
			continue
		}

		var hdrBuf [HeaderSize]byte
		if _, err := io.ReadFull(r, hdrBuf[:]); err != nil {
			return Header{}, 0, err
		}
		h, err := DecodeHeader(hdrBuf[:])
		if err != nil {
			return Header{}, 0, err
		}

		payloadLen := int(tcpLen) - HeaderSize
		if uint32(payloadLen) != h.Length {
			// AoE length disagrees with framing: skip and resync.
			if err := skipBytes(r, uint32(payloadLen)); err != nil {
				return Header{}, 0, err
			}
			continue
		}

		return h, payloadLen, nil
	}
}

// skipBytes discards n bytes from r.
func skipBytes(r io.Reader, n uint32) error {
	_, err := io.CopyN(io.Discard, r, int64(n))
	return err
}
