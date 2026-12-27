package ads_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// ads.EncodeFrameSplit must produce the same bytes as
// ads.EncodeFrame over the concatenated payload.
func TestEncodeFrameSplitMatchesEncodeFrame(t *testing.T) {
	h := ads.Header{
		TargetPort: 851,
		SourcePort: 30001,
		CmdId:      ads.CmdWrite,
		StateFlags: ads.StateFlagRequest,
		Length:     15,
		InvokeId:   42,
	}
	pre := []byte{1, 2, 3, 4}
	data := []byte{5, 6, 7, 8, 9, 0, 1, 2, 3, 4, 5}
	got := ads.EncodeFrameSplit(h, pre, data)
	joined := append(append([]byte{}, pre...), data...)
	want := ads.EncodeFrame(h, joined)
	if !bytes.Equal(got, want) {
		t.Fatalf("ads.EncodeFrameSplit != EncodeFrame:\n got %x\nwant %x", got, want)
	}
}

// ads.WriteRequest.EncodeHeader must match the first 12
// bytes of the full Encode output.
func TestWriteRequestEncodeHeader(t *testing.T) {
	w := ads.WriteRequest{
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
