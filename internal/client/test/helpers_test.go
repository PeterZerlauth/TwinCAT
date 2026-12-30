package client_test

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"github.com/PeterZerlauth/TwinCAT/internal/client"
)

// Fake-router scaffolding for the black-box client tests.
// The fake is a TCP listener answering scripted frames;
// clients attach through the public DialTimeout API.

const testPort = 30005

func mustTestNetId(t *testing.T) ads.NetId {
	t.Helper()
	n, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	return n
}

// fakeResp is one scripted router answer.
// A nil answer stays silent (timeout tests).
type fakeResp struct {
	code         uint32        // header ErrorCode (router errors)
	payload      []byte        // response payload
	invokeId     *uint32       // override the echoed InvokeId (mismatch tests)
	delay        time.Duration // hold the response back before writing it
	stateRequest bool          // flag the answer as a request (protocol-error test)
}

// newFakeClient builds a client.Client over a fake router.
func newFakeClient(t *testing.T, timeout time.Duration, handle func(ads.Header, []byte) *fakeResp) *client.Client {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	routNetId := mustTestNetId(t)
	go serveFake(ln, routNetId, handle)
	c, err := client.DialTimeout(ln.Addr().String(), timeout)
	if err != nil {
		t.Fatalf("dial fake router: %v", err)
	}
	t.Cleanup(func() {
		_ = ln.Close()
		_ = c.Close()
	})
	return c
}

// serveFake answers one client: the PortConnect
// handshake, then scripted frames until the conn dies.
func serveFake(ln net.Listener, routNetId ads.NetId, handle func(ads.Header, []byte) *fakeResp) {
	conn, err := ln.Accept()
	if err != nil {
		return // listener closed during test cleanup
	}
	defer conn.Close()
	if _, err := io.ReadFull(conn, make([]byte, ads.PortConnectRequestSize)); err != nil {
		return
	}
	if _, err := conn.Write(ads.EncodePortConnectResponse(routNetId, testPort)); err != nil {
		return
	}
	for {
		hdr, payload, err := ads.DecodeFrame(conn)
		if err != nil {
			return
		}
		resp := answer(hdr, payload, handle)
		if resp == nil {
			continue
		}
		if resp.delay > 0 {
			time.Sleep(resp.delay)
		}
		respHdr := ads.Header{
			TargetNetId: hdr.SourceNetId,
			TargetPort:  hdr.SourcePort,
			SourceNetId: routNetId,
			SourcePort:  hdr.TargetPort,
			CmdId:       hdr.CmdId,
			StateFlags:  ads.StateFlagResponse,
			Length:      uint32(len(resp.payload)),
			ErrorCode:   resp.code,
			InvokeId:    hdr.InvokeId,
		}
		if resp.stateRequest {
			respHdr.StateFlags = ads.StateFlagRequest
		}
		if resp.invokeId != nil {
			respHdr.InvokeId = *resp.invokeId
		}
		if _, err := conn.Write(ads.EncodeFrame(respHdr, resp.payload)); err != nil {
			return
		}
	}
}

// answer runs handle, reshaping a 0xF003 lookup as a
// CmdRead for handlers that script the read shape.
func answer(hdr ads.Header, payload []byte, handle func(ads.Header, []byte) *fakeResp) *fakeResp {
	resp := handle(hdr, payload)
	if resp == nil && hdr.CmdId == ads.CmdReadWrite {
		// CreateHandle resolves via ReadWrite
		// 0xF003; retry handlers scripting the CmdRead shape.
		if h2, p2, ok := handleLookupReq(hdr, payload); ok {
			resp = handle(h2, p2)
		}
	}
	return resp
}

// silentHandler never answers requests.
func silentHandler(ads.Header, []byte) *fakeResp { return nil }

// readDataPayload builds a CmdRead success payload.
func readDataPayload(data []byte) []byte {
	p := make([]byte, 8, 8+len(data))
	binary.LittleEndian.PutUint32(p[0:4], 0)
	binary.LittleEndian.PutUint32(p[4:8], uint32(len(data)))
	return append(p, data...)
}

// parseReadReq parses a ReadRequest payload header.
func parseReadReq(t *testing.T, payload []byte) (group, offset, size uint32, tail []byte) {
	t.Helper()
	if len(payload) < 12 {
		t.Fatalf("read request too short: %d", len(payload))
	}
	group = binary.LittleEndian.Uint32(payload[0:4])
	offset = binary.LittleEndian.Uint32(payload[4:8])
	size = binary.LittleEndian.Uint32(payload[8:12])
	return group, offset, size, payload[12:]
}

// parseReadWriteReq parses a ReadWriteRequest header.
func parseReadWriteReq(t *testing.T, payload []byte) (group, offset, readSize, writeSize uint32, writeData []byte) {
	t.Helper()
	if len(payload) < 16 {
		t.Fatalf("read/write request too short: %d", len(payload))
	}
	group = binary.LittleEndian.Uint32(payload[0:4])
	offset = binary.LittleEndian.Uint32(payload[4:8])
	readSize = binary.LittleEndian.Uint32(payload[8:12])
	writeSize = binary.LittleEndian.Uint32(payload[12:16])
	return group, offset, readSize, writeSize, payload[16:]
}

// handleLookupReq reshapes a name-based symbol group
// (0xF003/0xF004/0xF009) sent as CmdReadWrite into the
// CmdRead shape handlers script: a 12-byte header plus
// the NUL-terminated name as tail. The terminator is
// kept — it is part of the wire contract.
func handleLookupReq(hdr ads.Header, payload []byte) (ads.Header, []byte, bool) {
	if hdr.CmdId != ads.CmdReadWrite || len(payload) < 16 {
		return hdr, nil, false
	}
	group := binary.LittleEndian.Uint32(payload[0:4])
	switch group {
	case ads.IGrpSymHndByName, ads.IGrpSymValByName, ads.IGrpSymInfoByNameEx:
	default:
		return hdr, nil, false
	}
	out := make([]byte, 12, 12+len(payload)-16)
	binary.LittleEndian.PutUint32(out[0:4], group)
	binary.LittleEndian.PutUint32(out[4:8], binary.LittleEndian.Uint32(payload[4:8]))
	binary.LittleEndian.PutUint32(out[8:12], binary.LittleEndian.Uint32(payload[8:12]))
	out = append(out, payload[16:]...)
	hdr.CmdId = ads.CmdRead
	return hdr, out, true
}

// resultPayload builds a 4-byte {Result} response.
func resultPayload(result uint32) []byte {
	p := make([]byte, 4)
	binary.LittleEndian.PutUint32(p, result)
	return p
}
