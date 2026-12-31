package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// notifTestNetId is the router NetId stamped onto pushes.
var notifTestNetId = ads.NetId{0xC0, 0xA8, 64, 1}

// notifSrc is the ADD push destination in these tests.
var notifSrc = ads.Address{NetId: ads.NetId{9, 9, 9, 9}, Port: 30005}

// pushFrame is one frame from the push channel.
type pushFrame struct {
	hdr     ads.Header
	payload []byte
	err     error
}

// notifConn wires s.connW to a pipe and delivers frames.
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

// addReq builds a CmdAddDevNote request payload.
func addReq(igrp, iofs, cbSample uint32, transMode ads.TransMode, cycleTime uint32) []byte {
	return ads.AddDevNoteRequest{
		IGroup:    igrp,
		IOffset:   iofs,
		CbSample:  cbSample,
		TransMode: uint32(transMode),
		CycleTime: cycleTime,
	}.Encode()
}

// callSrc sends one request from an explicit source.
func callSrc(t *testing.T, s *Server, src ads.Address, cmdId uint16, payload []byte) (ads.Header, []byte) {
	t.Helper()
	hdr, resp, err := s.HandleFrame(src, reqHeader(cmdId), payload)
	if err != nil {
		t.Fatalf("HandleFrame: %v", err)
	}
	return hdr, resp
}

// readPush waits for one frame or fails on timeout.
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

// expectNoPush fails if any frame arrives in time.
func expectNoPush(t *testing.T, frames chan pushFrame, d time.Duration) {
	t.Helper()
	select {
	case pf := <-frames:
		t.Fatalf("unexpected frame: cmdId 0x%04X err %v", pf.hdr.CmdId, pf.err)
	case <-time.After(d):
	}
}

// drainPush drops frames that already arrived.
func drainPush(frames chan pushFrame) {
	for {
		select {
		case <-frames:
		default:
			return
		}
	}
}

// assertPushSample checks a push frame's sample.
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

// TestAddDevNoteNoConn checks ADD without a conn.
func TestAddDevNoteNoConn(t *testing.T) {
	s := testServer(t)
	_, payload := call(t, s, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerOnCha, 0))
	if len(payload) != 4 || u32At(payload, 0) != ads.ErrNotifyClientUnknown.Code {
		t.Errorf("payload = %x, want 4-byte ErrNotifyClientUnknown (0x%X)",
			payload, ads.ErrNotifyClientUnknown.Code)
	}
}

// TestAddDevNoteValidation checks ADD response shapes.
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
		{"name group without tail", addReq(ads.IGrpSymHndByName, 1, 4, ads.TransServerOnCha, 0), ads.ErrDeviceInvalidParam.Code},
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

	// Second ADD: distinct handle; oversized cbSample OK.
	_, payload = callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 2, 8, ads.TransServerOnCha, 0))
	h2 := u32At(payload, 4)
	if len(payload) != 8 || h2 == 0 || h2 == h1 {
		t.Errorf("second ADD: handles = %d, %d, want distinct non-zero", h1, h2)
	}
}

// TestDelDevNote checks the DEL shapes.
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

// TestDevNoteOnChaPush verifies the ONCHA contract.
func TestDevNoteOnChaPush(t *testing.T) {
	s := testServer(t)
	frames := notifConn(t, s)

	// ADD an ONCHA watch on MAIN.nCounter.
	_, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(ads.IGrpSymValByHnd, 1, 4, ads.TransServerOnCha, 0))
	h := u32At(payload, 4)

	// Write 43: one push carrying 43.
	newVal := []byte{43, 0, 0, 0}
	call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 4, newVal...))
	assertPushSample(t, readPush(t, frames, time.Second), h, newVal)

	// Same value again: no push.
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

// TestDevNoteCyclePush verifies SERVERCYCLE.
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

	// Value changed: next push carries the new one.
	call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 4, 99, 0, 0, 0))
	assertPushSample(t, readPush(t, frames, 2*time.Second), h, []byte{99, 0, 0, 0})

	// DEL halts the ticker.
	_, payload = call(t, s, ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: h}.Encode())
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Fatalf("DEL: payload = %x, want 4 zero bytes", payload)
	}
	time.Sleep(3 * cycle)
	drainPush(frames)
	expectNoPush(t, frames, 3*cycle)
}

// TestServeTeardownStopsNotifications checks teardown.
func TestServeTeardownStopsNotifications(t *testing.T) {
	s := testServer(t)
	srvConn, cliConn := net.Pipe()
	t.Cleanup(func() { cliConn.Close() })
	done := make(chan error, 1)
	go func() { done <- s.Serve(srvConn) }()

	// ADD via the conn: Serve answers on the same conn.
	// EncodeFrame does not rewrite Length.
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

	// The conn dies: Serve returns io.EOF.
	cliConn.Close()
	if err := <-done; !errors.Is(err, io.EOF) {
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

// hookGroup is a custom index group served by hooks in
// the raw-notification tests below.
const hookGroup = 0x8000

// u32LE builds a 4-byte little-endian value.
func u32LE(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

// hookCounterServer serves hookGroup as an atomic
// 4-byte counter via read/write/readWrite hooks.
func hookCounterServer(t *testing.T) *Server {
	t.Helper()
	s := testServer(t)
	var counter atomic.Uint32
	counter.Store(7)
	s.OnRead = func(iGroup, iOffset uint, length int) ([]byte, error) {
		if iGroup != hookGroup {
			return nil, ads.ErrInvalidGroup
		}
		return u32LE(counter.Load()), nil
	}
	s.OnWrite = func(iGroup, iOffset uint, data []byte) error {
		if iGroup != hookGroup {
			return ads.ErrInvalidGroup
		}
		if len(data) >= 4 {
			counter.Store(binary.LittleEndian.Uint32(data))
		}
		return nil
	}
	s.OnReadWrite = func(iGroup, iOffset uint, readSize int, writeData []byte) ([]byte, error) {
		if iGroup != hookGroup {
			return nil, ads.ErrInvalidGroup
		}
		if len(writeData) >= 4 {
			counter.Store(binary.LittleEndian.Uint32(writeData))
		}
		return u32LE(counter.Load()), nil
	}
	return s
}

// TestNotifyRawCyclePush verifies SERVERCYCLE on a raw
// index group served by hooks.
func TestNotifyRawCyclePush(t *testing.T) {
	s := hookCounterServer(t)
	frames := notifConn(t, s)

	const cycle = 20 * time.Millisecond
	cycleTime := uint32(cycle / (100 * time.Nanosecond)) // 100ns units
	_, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(hookGroup, 0, 4, ads.TransServerCycle, cycleTime))
	if len(payload) != 8 {
		t.Fatalf("ADD payload = %x, want 8 bytes {Result, hNotify}", payload)
	}
	h := u32At(payload, 4)
	if h == 0 {
		t.Fatal("hNotify = 0, want non-zero")
	}

	// Two ticks: both pushes carry the counter (7).
	for i := 0; i < 2; i++ {
		assertPushSample(t, readPush(t, frames, 2*time.Second), h, u32LE(7))
	}

	// The hook write changes the value: the next push
	// carries the new one.
	call(t, s, ads.CmdWrite, readPayload(hookGroup, 0, 4, 9, 0, 0, 0))
	assertPushSample(t, readPush(t, frames, 2*time.Second), h, u32LE(9))

	// DEL halts the ticker.
	_, payload = call(t, s, ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: h}.Encode())
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Fatalf("DEL: payload = %x, want 4 zero bytes", payload)
	}
	time.Sleep(3 * cycle)
	drainPush(frames)
	expectNoPush(t, frames, 3*cycle)
}

// TestNotifyRawOnChaEvent verifies event-driven ONCHA on
// a raw index group: writes re-read and push changes.
func TestNotifyRawOnChaEvent(t *testing.T) {
	s := hookCounterServer(t)
	frames := notifConn(t, s)

	_, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(hookGroup, 0, 4, ads.TransServerOnCha, 0))
	h := u32At(payload, 4)

	// Write 1: one push carrying 1.
	call(t, s, ads.CmdWrite, readPayload(hookGroup, 0, 4, 1, 0, 0, 0))
	assertPushSample(t, readPush(t, frames, time.Second), h, u32LE(1))

	// Same value again: no push.
	call(t, s, ads.CmdWrite, readPayload(hookGroup, 0, 4, 1, 0, 0, 0))
	expectNoPush(t, frames, 100*time.Millisecond)

	// READ_WRITE path → push with the post-write value.
	call(t, s, ads.CmdReadWrite, rwPayload(hookGroup, 0, 4, 2, 0, 0, 0))
	assertPushSample(t, readPush(t, frames, time.Second), h, u32LE(2))
}

// TestNotifyRawOnChaSampling verifies raw ONCHA with a
// sampling interval: pushes carry only changed values.
func TestNotifyRawOnChaSampling(t *testing.T) {
	s := hookCounterServer(t)
	frames := notifConn(t, s)

	const cycle = 50 * time.Millisecond
	cycleTime := uint32(cycle / (100 * time.Nanosecond)) // 100ns units
	_, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
		addReq(hookGroup, 0, 4, ads.TransServerOnCha, cycleTime))
	h := u32At(payload, 4)

	// A sampling watch is not event-driven: the fast-path
	// counter stays zero.
	s.notifyMu.Lock()
	raw := s.rawOnchaWatchers.Load()
	s.notifyMu.Unlock()
	if raw != 0 {
		t.Errorf("rawOnchaWatchers = %d, want 0 for a sampling watch", raw)
	}

	// Unchanged value: no pushes over several ticks.
	expectNoPush(t, frames, 3*cycle)

	// Write 8: the next tick pushes exactly once, then
	// the value stops changing.
	call(t, s, ads.CmdWrite, readPayload(hookGroup, 0, 4, 8, 0, 0, 0))
	assertPushSample(t, readPush(t, frames, 3*cycle), h, u32LE(8))
	expectNoPush(t, frames, 3*cycle)
}

// TestNotifyRawInvalidGroup checks that ADD on a group
// the server cannot read fails with the read error.
func TestNotifyRawInvalidGroup(t *testing.T) {
	s := testServer(t)
	frames := notifConn(t, s)

	modes := []struct {
		mode      ads.TransMode
		cycleTime uint32
	}{
		{ads.TransServerCycle, 20000}, // 2ms: past the floor
		{ads.TransServerOnCha, 0},
	}
	for _, m := range modes {
		_, payload := callSrc(t, s, notifSrc, ads.CmdAddDevNote,
			addReq(0x9999, 0, 4, m.mode, m.cycleTime))
		if len(payload) != 4 || u32At(payload, 0) != ads.ErrInvalidGroup.Code {
			t.Errorf("mode %d: payload = %x, want 4-byte ErrInvalidGroup",
				m.mode, payload)
		}
	}
	expectNoPush(t, frames, 50*time.Millisecond) // rejections never register
}
