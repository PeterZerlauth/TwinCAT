package router

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestDeliverResponseRestoresClientPort: rewrites.
// Internal-port replies are re-addressed to claims.
func TestDeliverResponseRestoresClientPort(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001 // internal port, as serveConn would allocate

	srvAc, srvPc := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	// A client claiming port 30000 reads server port 851.
	req := requestHeader(ads.CmdRead, 5, testNetId, 851, 30000, []byte("q"))
	r.handleFrame(cliAc, req, []byte("q"))

	// Server conn sees the request stamped internally.
	fhdr, _ := srvPc.nextFrame(t)
	if fhdr.SourcePort != 30001 {
		t.Fatalf("forwarded source port = %d, want internal 30001", fhdr.SourcePort)
	}

	// Server replies to the internal port.
	resp := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  30001,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdRead,
		StateFlags:  ads.StateFlagResponse,
		InvokeId:    5,
		Length:      2,
	}
	r.handleFrame(srvAc, resp, []byte("ok"))

	// Client receives the reply re-addressed to 30000.
	hdr, payload := cliPc.nextFrame(t)
	if hdr.TargetPort != 30000 {
		t.Fatalf("delivered TargetPort = %d, want client-claimed 30000", hdr.TargetPort)
	}
	if hdr.SourcePort != 851 || hdr.InvokeId != 5 {
		t.Fatalf("delivered response = %+v", hdr)
	}
	if string(payload) != "ok" {
		t.Fatalf("delivered payload = %q, want %q", payload, "ok")
	}
}

// TestDeliverPushRestoresClientPort: push forwarding.
// cmdId decides push vs response; pending intact.
func TestDeliverPushRestoresClientPort(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001 // internal port, as serveConn would allocate
	r.mu.Lock()
	_ = r.bindPort(30001, kindClient, cliAc, nil)
	r.mu.Unlock()

	srvAc, srvPc := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	// Client claims 30000, sends ADD (0x06) to port 851.
	addPay := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: uint32(ads.TransServerOnCha),
	}.Encode()
	r.handleFrame(cliAc, requestHeader(ads.CmdAddDevNote, 5, testNetId, 851, 30000, addPay), addPay)

	// Server conn sees the ADD stamped internally.
	fhdr, fpay := srvPc.nextFrame(t)
	if fhdr.CmdId != ads.CmdAddDevNote || fhdr.SourcePort != 30001 {
		t.Fatalf("forwarded ADD = %+v, want cmdId 0x06 from internal port 30001", fhdr)
	}
	if !bytes.Equal(fpay, addPay) {
		t.Fatalf("forwarded ADD payload = %x, want %x", fpay, addPay)
	}

	// Server pushes to the internal port with router NetId.
	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 116444736000000000 + 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1, 2, 3, 4}}},
	}})
	push := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  30001,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdDevNote,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    9,
		Length:      uint32(len(pushPay)),
	}
	r.handleFrame(srvAc, push, pushPay)

	// Client receives the push re-addressed to 30000.
	hdr, payload := cliPc.nextFrame(t)
	if hdr.TargetPort != 30000 {
		t.Fatalf("delivered TargetPort = %d, want client-claimed 30000", hdr.TargetPort)
	}
	if hdr.CmdId != ads.CmdDevNote || hdr.SourcePort != 851 || hdr.InvokeId != 9 {
		t.Fatalf("delivered push header = %+v", hdr)
	}
	if !bytes.Equal(payload, pushPay) {
		t.Fatalf("delivered payload = %x, want %x", payload, pushPay)
	}

	// Response-flagged push is still delivered as push.
	respFlagged := push
	respFlagged.StateFlags = ads.StateFlagResponse
	r.handleFrame(srvAc, respFlagged, pushPay)
	hdr, payload = cliPc.nextFrame(t)
	if hdr.CmdId != ads.CmdDevNote || hdr.TargetPort != 30000 {
		t.Fatalf("response-flagged push = %+v, want delivered as push to port 30000", hdr)
	}
	if !bytes.Equal(payload, pushPay) {
		t.Fatalf("response-flagged push payload = %x, want %x", payload, pushPay)
	}

	// Pushes consumed no pending; ADD reply still arrives.
	resp := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  30001,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdAddDevNote,
		StateFlags:  ads.StateFlagResponse,
		InvokeId:    5,
		Length:      8,
	}
	r.handleFrame(srvAc, resp, []byte{0, 0, 0, 0, 1, 0, 0, 0})
	hdr, _ = cliPc.nextFrame(t)
	if hdr.CmdId != ads.CmdAddDevNote || hdr.TargetPort != 30000 || hdr.InvokeId != 5 {
		t.Fatalf("ADD response after pushes = %+v, want 0x06 to port 30000, invoke 5", hdr)
	}
}

// TestDeliverPushDropsNonClientTarget: push drops.
// Server/unknown targets drop; clients get pushes.
func TestDeliverPushDropsNonClientTarget(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001
	r.mu.Lock()
	_ = r.bindPort(30001, kindClient, cliAc, nil)
	r.mu.Unlock()

	srvAc, srvPc := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1}}},
	}})
	mkPush := func(targetPort uint16) ads.Header {
		return ads.Header{
			TargetNetId: testNetId,
			TargetPort:  targetPort,
			SourceNetId: testNetId,
			SourcePort:  851,
			CmdId:       ads.CmdDevNote,
			StateFlags:  ads.StateFlagRequest,
			InvokeId:    9,
			Length:      uint32(len(pushPay)),
		}
	}

	// Unknown target port: dropped.
	r.handleFrame(srvAc, mkPush(30099), pushPay)
	// Target is a server port: also dropped.
	r.handleFrame(srvAc, mkPush(851), pushPay)

	cliPc.mu.Lock()
	cliN := len(cliPc.writes)
	cliPc.mu.Unlock()
	srvPc.mu.Lock()
	srvN := len(srvPc.writes)
	srvPc.mu.Unlock()
	if cliN != 0 || srvN != 0 {
		t.Fatalf("drops wrote frames: client %d, server %d, want 0/0", cliN, srvN)
	}

	// Unclaimed client conn: push delivered unchanged.
	r.handleFrame(srvAc, mkPush(30001), pushPay)
	hdr, payload := cliPc.nextFrame(t)
	if hdr.TargetPort != 30001 || hdr.CmdId != ads.CmdDevNote {
		t.Fatalf("unclaimed-client push = %+v, want internal port 30001 unchanged", hdr)
	}
	if !bytes.Equal(payload, pushPay) {
		t.Fatalf("unclaimed-client payload = %x, want %x", payload, pushPay)
	}
}

// TestDeliverPushRejectsClientSource: H4 guard.
// Client-originated pushes are dropped.
func TestDeliverPushRejectsClientSource(t *testing.T) {
	r := newTestRouter()

	// Attacker client connection
	cliAc, _ := newPipeConn()
	cliAc.port = 30001
	r.mu.Lock()
	_ = r.bindPort(30001, kindClient, cliAc, nil)
	r.mu.Unlock()

	// Victim client connection
	victimAc, victimPc := newPipeConn()
	victimAc.port = 30002
	r.mu.Lock()
	_ = r.bindPort(30002, kindClient, victimAc, nil)
	victimAc.claimedPort = 30002
	r.mu.Unlock()

	pushPay := []byte{0x01, 0x02, 0x03, 0x04}
	hdr := ads.Header{
		CmdId:      ads.CmdDevNote,
		TargetPort: 30002,
	}

	// Attacker tries to push to victim
	r.handleFrame(cliAc, hdr, pushPay)

	// Victim should have received nothing
	victimPc.mu.Lock()
	n := len(victimPc.writes)
	victimPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("victim received %d frames from client source, want 0", n)
	}
}

// TestDeliverPushRejectsForeignNetId: H4 guard.
// Foreign TargetNetId drops; server source ok.
func TestDeliverPushRejectsForeignNetId(t *testing.T) {
	r := newTestRouter()

	// Victim client connection.
	victimAc, victimPc := newPipeConn()
	victimAc.port = 30002
	r.mu.Lock()
	_ = r.bindPort(30002, kindClient, victimAc, nil)
	victimAc.claimedPort = 30002
	r.mu.Unlock()

	// Valid server source: only TargetNetId can drop.
	srvAc, _ := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1}}},
	}})
	hdr := ads.Header{
		TargetNetId: ads.NetId{10, 0, 0, 0, 1, 1}, // not this router's NetId
		TargetPort:  30002,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdDevNote,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    9,
		Length:      uint32(len(pushPay)),
	}
	r.handleFrame(srvAc, hdr, pushPay)

	victimPc.mu.Lock()
	n := len(victimPc.writes)
	victimPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("victim received %d frames with foreign TargetNetId, want 0", n)
	}

	// Sanity: same push with this NetId is delivered.
	hdr.TargetNetId = testNetId
	r.handleFrame(srvAc, hdr, pushPay)
	gotHdr, _ := victimPc.nextFrame(t)
	if gotHdr.CmdId != ads.CmdDevNote || gotHdr.TargetPort != 30002 {
		t.Fatalf("delivered push = %+v, want 0x08 to port 30002", gotHdr)
	}
}

// TestDeliverPushLocalhostAlias: push-side alias.
// Local servers may push to it; routes may not.
func TestDeliverPushLocalhostAlias(t *testing.T) {
	r := newTestRouter()

	// Victim client connection.
	victimAc, victimPc := newPipeConn()
	victimAc.port = 30002
	r.mu.Lock()
	_ = r.bindPort(30002, kindClient, victimAc, nil)
	victimAc.claimedPort = 30002
	r.mu.Unlock()

	// Valid server source: only TargetNetId can drop.
	srvAc, _ := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1}}},
	}})
	mkHdr := func() ads.Header {
		return ads.Header{
			TargetNetId: ads.NetIdLocalhost,
			TargetPort:  30002,
			SourceNetId: testNetId,
			SourcePort:  851,
			CmdId:       ads.CmdDevNote,
			StateFlags:  ads.StateFlagRequest,
			InvokeId:    9,
			Length:      uint32(len(pushPay)),
		}
	}

	// Local server pushing to the alias: delivered.
	r.handleFrame(srvAc, mkHdr(), pushPay)
	gotHdr, _ := victimPc.nextFrame(t)
	if gotHdr.CmdId != ads.CmdDevNote || gotHdr.TargetPort != 30002 {
		t.Fatalf("delivered push = %+v, want 0x08 to port 30002", gotHdr)
	}

	// Route conn pushing to the alias: dropped.
	routeAc, routePc := newPipeConn()
	routeAc.isRoute = true
	r.handleFrame(routeAc, mkHdr(), pushPay)

	routePc.mu.Lock()
	n := len(routePc.writes)
	routePc.mu.Unlock()
	if n != 0 {
		t.Fatalf("route conn received %d frames, want 0 (push alias must not cross routes)", n)
	}
	victimPc.mu.Lock()
	n = len(victimPc.writes)
	victimPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("victim received %d extra frames, want 0", n)
	}
}
