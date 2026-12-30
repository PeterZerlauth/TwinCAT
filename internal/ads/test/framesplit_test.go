package ads_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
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

// ads.EncodeFrameSplitInto with a nil buffer must produce
// the same bytes as ads.EncodeFrameSplit.
func TestEncodeFrameSplitIntoMatchesSplit(t *testing.T) {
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

	got := ads.EncodeFrameSplitInto(nil, h, pre, data)
	want := ads.EncodeFrameSplit(h, pre, data)
	if !bytes.Equal(got, want) {
		t.Fatalf("EncodeFrameSplitInto(nil) != EncodeFrameSplit:\n got %x\nwant %x", got, want)
	}
}

// Encoding a smaller frame into a buffer that already has
// room must reuse the same backing array (no realloc) and
// still produce correct bytes.
func TestEncodeFrameSplitIntoReusesBuffer(t *testing.T) {
	h := ads.Header{CmdId: ads.CmdWrite, StateFlags: ads.StateFlagRequest}
	big := bytes.Repeat([]byte{0xAB}, 4096)
	small := []byte{1, 2, 3}

	buf := ads.EncodeFrameSplitInto(nil, h, big, nil)
	if len(buf) == 0 {
		t.Fatal("empty first frame")
	}
	base := &buf[0]

	got := ads.EncodeFrameSplitInto(buf, h, small, nil)
	if len(got) == 0 {
		t.Fatal("empty reused frame")
	}
	if &got[0] != base {
		t.Errorf("reused frame did not share the backing array")
	}
	want := ads.EncodeFrame(h, small)
	if !bytes.Equal(got, want) {
		t.Fatalf("reused frame bytes wrong:\n got %x\nwant %x", got, want)
	}
}

// Alternating large and small frames must stay correct as
// the buffer grows geometrically and is reused downward.
func TestEncodeFrameSplitIntoGrowthAndReuse(t *testing.T) {
	h := ads.Header{CmdId: ads.CmdRead, StateFlags: ads.StateFlagRequest}
	var buf []byte
	for _, n := range []int{10, 4096, 1, 8192, 10, 8192, 3} {
		data := bytes.Repeat([]byte{byte(n)}, n)
		buf = ads.EncodeFrameSplitInto(buf, h, data, nil)
		want := ads.EncodeFrame(h, data)
		if !bytes.Equal(buf, want) {
			t.Fatalf("size %d: EncodeFrameSplitInto != EncodeFrame:\n got %x\nwant %x",
				n, buf, want)
		}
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
