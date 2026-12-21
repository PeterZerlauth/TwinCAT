package ads

import (
	"encoding/binary"
	"io"
)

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
