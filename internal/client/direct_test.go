package client

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestDialDirectNoPortConnect: DialDirect skips the
// PortConnect handshake; the first bytes on the wire are
// an AoE frame stamped with the claimed NetId and port.
func TestDialDirectNoPortConnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	claim := mustTestNetId(t)
	const claimPort = uint16(30000)
	frames := make(chan ads.Header, 4)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		hdr, _, err := ads.DecodeFrame(conn)
		if err != nil {
			return
		}
		frames <- hdr
		// Answer the ReadState: result 0, AdsState run.
		payload := make([]byte, 8)
		binary.LittleEndian.PutUint16(payload[4:6], 5)
		resp := ads.Header{
			TargetNetId: hdr.SourceNetId,
			TargetPort:  hdr.SourcePort,
			SourceNetId: hdr.TargetNetId,
			SourcePort:  hdr.TargetPort,
			CmdId:       hdr.CmdId,
			StateFlags:  ads.StateFlagResponse,
			Length:      uint32(len(payload)),
			InvokeId:    hdr.InvokeId,
		}
		_, _ = conn.Write(ads.EncodeFrame(resp, payload))
		_ = conn.Close()
	}()

	c, err := DialDirect(ln.Addr().String(), claim, claimPort)
	if err != nil {
		t.Fatalf("DialDirect: %v", err)
	}
	defer func() { _ = c.Close() }()

	if err := c.Connect("192.168.56.1.1.1", 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	state, err := c.ReadState()
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	if state.AdsState != 5 {
		t.Errorf("AdsState = %d, want 5", state.AdsState)
	}

	select {
	case hdr := <-frames:
		if hdr.SourceNetId != claim {
			t.Errorf("SourceNetId = %s, want %s", hdr.SourceNetId, claim)
		}
		if hdr.SourcePort != claimPort {
			t.Errorf("SourcePort = %d, want %d", hdr.SourcePort, claimPort)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no frame arrived")
	}
}

// TestDialDirectRejectsZeroNetId: a zero source NetId is
// unroutable; DialDirect refuses it before dialling.
func TestDialDirectRejectsZeroNetId(t *testing.T) {
	_, err := DialDirect("127.0.0.1:1", ads.NetId{}, 30000)
	if err == nil {
		t.Fatal("want error for zero NetId")
	}
}
