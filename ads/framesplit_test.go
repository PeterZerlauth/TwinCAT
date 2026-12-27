package ads

import (
	"bytes"
	"testing"
)

// EncodeFrameSplit must produce the same bytes as
// EncodeFrame over the concatenated payload.
func TestEncodeFrameSplitMatchesEncodeFrame(t *testing.T) {
	h := Header{
		TargetPort: 851,
		SourcePort: 30001,
		CmdId:      CmdWrite,
		StateFlags: StateFlagRequest,
		Length:     15,
		InvokeId:   42,
	}
	pre := []byte{1, 2, 3, 4}
	data := []byte{5, 6, 7, 8, 9, 0, 1, 2, 3, 4, 5}
	got := EncodeFrameSplit(h, pre, data)
	joined := append(append([]byte{}, pre...), data...)
	want := EncodeFrame(h, joined)
	if !bytes.Equal(got, want) {
		t.Fatalf("EncodeFrameSplit != EncodeFrame:\n got %x\nwant %x", got, want)
	}
}

// WriteRequest.EncodeHeader must match the first 12
// bytes of the full Encode output.
func TestWriteRequestEncodeHeader(t *testing.T) {
	w := WriteRequest{
		IGroup:  0xF005,
		IOffset: 42,
		Size:    11,
		Data:    []byte{5, 6, 7, 8, 9, 0, 1, 2, 3, 4, 5},
	}
	full := w.Encode()
	if !bytes.Equal(w.EncodeHeader(), full[:12]) {
		t.Fatalf("EncodeHeader != Encode()[:12]:\n got %x\nwant %x",
			w.EncodeHeader(), full[:12])
	}
}
