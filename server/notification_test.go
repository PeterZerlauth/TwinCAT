package server

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// notifTestNetId is the router NetId the test server stamps onto pushes —
// s.netId, the identity learned from the router at registration.
var notifTestNetId = ads.NetId{0xC0, 0xA8, 64, 1}

// notifSrc is the source address of ADD requests in these tests: the push
// destination the server stamps onto every push frame (the router
// restores the client's claimed port when it delivers the push).
var notifSrc = ads.Addr{NetId: ads.NetId{9, 9, 9, 9}, Port: 30005}

// pushFrame is one frame read from the server's push channel.
type pushFrame struct {
	hdr     ads.Header
	payload []byte
	err     error
}

// notifConn wires s.connW to a pipe and returns a channel delivering every
// frame the server writes to it. The reader goroutine keeps draining the
// pipe, so server writes never block on a slow test. It also stamps the
// server identity (netId/port) the pushes are verified against.
func notifConn(t *testing.T, s *Server) chan pushFrame {
	t.Helper()
	s.mu.Lock()
	s.netId = notifTestNetId
	s.port = 851
	s.mu.Unlock()

	srvConn, cliConn := net.Pipe()
	s.notifyMu.Lock()
	s.connW = &connWriter{conn: srvConn}
	s.notifyMu.Unlock()
	t.Cleanup(func() { srvConn.Close(); cliConn.Close() })

	frames := make(chan pushFrame)
	go func() {
		for {
			hdr, payload, err := ads.DecodeFrame(cliConn)
			frames <- pushFrame{hdr, payload, err}
			if err != nil {
				return
			}
		}
	}()
	return frames
}

// addReq builds a CmdAddDevNote request payload from the grounded
// AdsAddDeviceNotificationRequest fields (AmsHeader.h:92-116).
func addReq(igrp, iofs, cbSample, transMode, cycleTime uint32) []byte {
	return ads.AddDevNoteRequest{
		IGroup:    igrp,
		IOffset:   iofs,
		CbSample:  cbSample,
		TransMode: transMode,
		CycleTime: cycleTime,
	}.Encode()
}

// callSrc dispatches one request with an explicit source address — the ADD
// push target.
func callSrc(t *testing.T, s *Server, src ads.Addr, cmdId uint16, payload []byte) (ads.Header, []byte) {
	t.Helper()
	hdr, resp, err := s.HandleFrame(src, reqHeader(cmdId), payload)
	if err != nil {
		t.Fatalf("HandleFrame: %v", err)
	}
	return hdr, resp
}

// readPush waits up to d for one frame on the push channel and fails the
// test on timeout or read error.
func readPush(t *testing.T, frames chan pushFrame, d time.Duration) pushFrame {
	t.Helper()
	select {
	case pf := <-frames:
		if pf.err != nil {
			t.Fatalf("push conn: %v", pf.err)
		}
		return pf
	case <-time.After(d):
		t.Fatal("timed out waiting for a push frame")
		return pushFrame{}
	}
}

// expectNoPush waits d and fails the test if any frame arrives.
func expectNoPush(t *testing.T, frames chan pushFrame, d time.Duration) {
	t.Helper()
	select {
	case pf := <-frames:
		t.Fatalf("unexpected frame: cmdId 0x%04X err %v", pf.hdr.CmdId, pf.err)
	case <-time.After(d):
	}
}

// drainPush drops every frame that has already arrived (used after a DEL,
// where one in-flight push may still land).
func drainPush(frames chan pushFrame) {
	for {
		select {
		case <-frames:
		default:
			return
		}
	}
}

// assertPushSample checks one push frame: cmdId 0x08, the server identity
// and the ADD source port in the header, a parseable stamp stream, and
// exactly one sample carrying the expected handle and value.
func assertPushSample(t *testing.T, pf pushFrame, wantHandle uint32, wantValue []byte) {
	t.Helper()
	if pf.hdr.CmdId != ads.CmdDevNote {
		t.Errorf("CmdId = 0x%04X, want CmdDevNote", pf.hdr.CmdId)
	}
	if pf.hdr.TargetNetId != notifTestNetId {
		t.Errorf("TargetNetId = %v, want the router NetId %v", pf.hdr.TargetNetId, notifTestNetId)
	}
	if pf.hdr.TargetPort != notifSrc.Port {
		t.Errorf("TargetPort = %d, want %d (the ADD source port)", pf.hdr.TargetPort, notifSrc.Port)
	}
	if pf.hdr.SourceNetId != notifTestNetId || pf.hdr.SourcePort != 851 {
		t.Errorf("source = %v:%d, want the server identity %v:851",
			pf.hdr.SourceNetId, pf.hdr.SourcePort, notifTestNetId)
	}
	if pf.hdr.InvokeId == 0 {
		t.Error("InvokeId = 0, want non-zero (header contract)")
	}
	if pf.hdr.Length != uint32(len(pf.payload)) {
		t.Errorf("Length = %d, want %d (payload length)", pf.hdr.Length, len(pf.payload))
	}
	push, err := ads.ParseDevNotePush(pf.payload)
	if err != nil {
		t.Fatalf("ParseDevNotePush: %v", err)
	}
	if len(push.Stamps) != 1 {
		t.Fatalf("stamps = %d, want 1", len(push.Stamps))
	}
	st := push.Stamps[0]
	if st.Timestamp < filetimeEpoch {
		t.Errorf("timestamp = %d, want a FILETIME >= epoch %d", st.Timestamp, filetimeEpoch)
	}
	if len(st.Samples) != 1 {
		t.Fatalf("samples = %d, want 1", len(st.Samples))
	}
	if st.Samples[0].Handle != wantHandle {
		t.Errorf("sample handle = %d, want %d", st.Samples[0].Handle, wantHandle)
	}
	if !bytes.Equal(st.Samples[0].Data, wantValue) {
		t.Errorf("sample data = %x, want %x", st.Samples[0].Data, wantValue)
	}
}

// TestAddDevNoteNoConn verifies the in-process router path: without a
// Serve-registered conn there is nowhere to push, so ADD fails with
// ErrNotifyClientUnknown instead of registering a dead notification.
func TestAddDevNoteNoConn(t *testing.T) {
	s := testServer(t)
	_, payload := call(t, s, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerOnCha, 0))
	if len(payload) != 4 || u32At(payload, 0) != ads.ErrNotifyClientUnknown.Code {
		t.Errorf("payload = %x, want 4-byte ErrNotifyClientUnknown (0x%X)",
			payload, ads.ErrNotifyClientUnknown.Code)
	}
}

// TestAddDevNoteValidation checks every rejected ADD shape answers the
// 4-byte {Result} payload, and that a valid ADD answers the 8-byte
// {Result=0, hNotify≠0} shape the client's ReceiveFrame bound requires
// (AmsConnection.cpp:317-332, AdsLib.cpp:262-268).
func TestAddDevNoteValidation(t *testing.T) {
	s := testServer(t)
	frames := notifConn(t, s)

	tests := []struct {
		name    string
		payload []byte
		want    uint32
	}{
		{"short payload", []byte{1, 2, 3}, ads.ErrDeviceInvalidParam.Code},
		{"trans mode 0", addReq(ads.IGrpSymValByHnd, 1, 4, 0, 0), ads.ErrTransModeNotSupported.Code},
		{"trans mode 5", addReq(ads.IGrpSymValByHnd, 1, 4, 5, 0), ads.ErrTransModeNotSupported.Code},
		{"group 0xF003", addReq(ads.IGrpSymHndByName, 1, 4, ads.TransServerOnCha, 0), ads.ErrInvalidGroup.Code},
		{"unknown handle", addReq(ads.IGrpSymValByHnd, 99, 4, ads.TransServerOnCha, 0), ads.ErrSymbolNotFound.Code},
		{"cbSample below symbol size", addReq(ads.IGrpSymValByHnd, 1, 3, ads.TransServerOnCha, 0), ads.ErrInvalidWatchSize.Code},
		{"cycle without cycleTime", addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerCycle, 0), ads.ErrDeviceInvalidParam.Code},
		{"cycle below 1ms floor", addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerCycle, 1), ads.ErrDeviceInvalidParam.Code},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, payload := call(t, s, ads.CmdAddDevNote, tt.payload)
			if len(payload) != 4 || u32At(payload, 0) != tt.want {
				t.Errorf("payload = %x, want 4-byte 0x%X", payload, tt.want)
			}
		})
	}
	expectNoPush(t, frames, 50*time.Millisecond) // rejections never register

	// Valid ONCHA ADD: exactly 8 bytes {Result=0, hNotify≠0}.
	hdr, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerOnCha, 0))
	if hdr.CmdId != ads.CmdAddDevNote || hdr.StateFlags != ads.StateFlagResponse {
		t.Errorf("response header: cmdId 0x%04X state 0x%04X", hdr.CmdId, hdr.StateFlags)
	}
	if len(payload) != 8 {
		t.Fatalf("payload = %d bytes, want exactly 8", len(payload))
	}
	if got := u32At(payload, 0); got != 0 {
		t.Errorf("Result = 0x%X, want 0", got)
	}
	h1 := u32At(payload, 4)
	if h1 == 0 {
		t.Fatal("hNotify = 0, want non-zero")
	}

	// A second ADD gets a distinct non-zero handle; an oversized cbSample
	// (client may declare more than the symbol needs) is accepted.
	_, payload = callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 2, 8, ads.TransServerOnCha, 0))
	h2 := u32At(payload, 4)
	if len(payload) != 8 || h2 == 0 || h2 == h1 {
		t.Errorf("second ADD: handles = %d, %d, want distinct non-zero", h1, h2)
	}
}

// TestDelDevNote checks the DEL shapes: 4-byte {Result}, unknown handles
// are ErrNotifyHandleInvalid, and a handle works exactly once.
func TestDelDevNote(t *testing.T) {
	s := testServer(t)
	frames := notifConn(t, s)

	// Unknown handle.
	_, payload := call(t, s, ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: 42}.Encode())
	if len(payload) != 4 || u32At(payload, 0) != ads.ErrNotifyHandleInvalid.Code {
		t.Errorf("unknown handle: payload = %x, want 4-byte ErrNotifyHandleInvalid", payload)
	}

	// Short payload.
	_, payload = call(t, s, ads.CmdDelDevNote, []byte{1, 2})
	if len(payload) != 4 || u32At(payload, 0) != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("short payload: payload = %x, want 4-byte ErrDeviceInvalidParam", payload)
	}

	// ADD, DEL, DEL again.
	_, payload = callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerOnCha, 0))
	h := u32At(payload, 4)
	_, payload = call(t, s, ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: h}.Encode())
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Errorf("DEL: payload = %x, want 4 zero bytes", payload)
	}
	_, payload = call(t, s, ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: h}.Encode())
	if len(payload) != 4 || u32At(payload, 0) != ads.ErrNotifyHandleInvalid.Code {
		t.Errorf("second DEL: payload = %x, want ErrNotifyHandleInvalid", payload)
	}
	expectNoPush(t, frames, 50*time.Millisecond)
}

// TestDevNoteOnChaPush verifies the ONCHA contract: a write to a watched
// symbol pushes the new value with CmdDevNote; a write that does not
// change the value, or a write to another symbol, pushes nothing. The
// READ_WRITE (0x09) path triggers the notification as well.
func TestDevNoteOnChaPush(t *testing.T) {
	s := testServer(t)
	frames := notifConn(t, s)

	// ADD an ONCHA watch on MAIN.nCounter (handle 1, DINT, 4 bytes).
	_, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerOnCha, 0))
	h := u32At(payload, 4)

	// Write 43 → one push carrying 43. (readPayload doubles as the WRITE
	// request builder: 12-byte AoERequestHeader plus data, as in
	// TestHandleFrameWrite.)
	newVal := []byte{43, 0, 0, 0}
	call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 4, newVal...))
	assertPushSample(t, readPush(t, frames, time.Second), h, newVal)

	// Same value again → no push (the ONCHA baseline is the last pushed
	// value).
	call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 4, newVal...))
	expectNoPush(t, frames, 100*time.Millisecond)

	// Another symbol → no push.
	call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 2, 1, 0))
	expectNoPush(t, frames, 100*time.Millisecond)

	// READ_WRITE path → push with the post-write value.
	rwVal := []byte{7, 0, 0, 0}
	call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSymValByHnd, 1, 4, rwVal...))
	assertPushSample(t, readPush(t, frames, time.Second), h, rwVal)
}

// TestDevNoteCyclePush verifies the SERVERCYCLE contract: the symbol's
// current value is pushed on every tick, and DEL halts the ticker.
func TestDevNoteCyclePush(t *testing.T) {
	s := testServer(t)
	frames := notifConn(t, s)

	const cycle = 20 * time.Millisecond
	cycleTime := uint32(cycle / (100 * time.Nanosecond)) // 100ns units

	_, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerCycle, cycleTime))
	h := u32At(payload, 4)

	// Two ticks: both pushes carry the current value (42).
	for i := 0; i < 2; i++ {
		assertPushSample(t, readPush(t, frames, 2*time.Second), h, []byte{42, 0, 0, 0})
	}

	// The value changed between ticks: the next push carries the new one.
	call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 4, 99, 0, 0, 0))
	assertPushSample(t, readPush(t, frames, 2*time.Second), h, []byte{99, 0, 0, 0})

	// DEL halts the ticker: after draining any in-flight push (one tick's
	// work may still be in flight when the DEL lands), nothing more
	// arrives.
	_, payload = call(t, s, ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: h}.Encode())
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Fatalf("DEL: payload = %x, want 4 zero bytes", payload)
	}
	time.Sleep(3 * cycle)
	drainPush(frames)
	expectNoPush(t, frames, 3*cycle)
}

// TestServeTeardownStopsNotifications verifies Serve registers the push
// channel, serves an ADD over the conn, and tears the whole notification
// registry down when the conn dies: connW detaches, the registry empties,
// and Serve returns the read error.
func TestServeTeardownStopsNotifications(t *testing.T) {
	s := testServer(t)
	srvConn, cliConn := net.Pipe()
	t.Cleanup(func() { cliConn.Close() })
	done := make(chan error, 1)
	go func() { done <- s.Serve(srvConn) }()

	// ADD via the conn: Serve answers it on the same conn. EncodeFrame
	// does not rewrite Length, so the hand-built header carries it.
	addPay := addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerOnCha, 0)
	req := ads.Header{
		TargetNetId: ads.NetId{1, 1},
		TargetPort:  851,
		SourceNetId: ads.NetId{2, 2},
		SourcePort:  30001,
		CmdId:       ads.CmdAddDevNote,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    7,
		Length:      uint32(len(addPay)),
	}
	if _, err := cliConn.Write(ads.EncodeFrame(req, addPay)); err != nil {
		t.Fatalf("write ADD: %v", err)
	}
	hdr, payload, err := ads.DecodeFrame(cliConn)
	if err != nil {
		t.Fatalf("read ADD response: %v", err)
	}
	if hdr.CmdId != ads.CmdAddDevNote || hdr.StateFlags != ads.StateFlagResponse {
		t.Errorf("response header: cmdId 0x%04X state 0x%04X", hdr.CmdId, hdr.StateFlags)
	}
	if len(payload) != 8 || u32At(payload, 0) != 0 || u32At(payload, 4) == 0 {
		t.Fatalf("ADD payload = %x, want {Result=0, hNotify≠0}", payload)
	}

	s.notifyMu.Lock()
	connW := s.connW != nil
	n := len(s.notifies)
	s.notifyMu.Unlock()
	if !connW {
		t.Error("connW = nil while Serve is running")
	}
	if n != 1 {
		t.Errorf("registry = %d notifications, want 1", n)
	}

	// The conn dies: Serve returns io.EOF and tears everything down.
	cliConn.Close()
	if err := <-done; err != io.EOF {
		t.Errorf("Serve err = %v, want io.EOF", err)
	}
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	if s.connW != nil {
		t.Error("connW still set after Serve exit")
	}
	if len(s.notifies) != 0 {
		t.Errorf("registry = %d notifications after teardown, want 0", len(s.notifies))
	}
}
