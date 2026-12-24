package server

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	zalloc "github.com/PeterZerlauth/TwinCAT/server/internal_zalloc"
)

// Device notifications (roadmap S3 phase 2): a client registers interest in
// one symbol with CmdAddDevNote (0x06), the server pushes the symbol's
// value with CmdDevNote (0x08) — periodically in SERVERCYCLE mode or on
// every change in SERVERONCHA mode — and the client cancels with
// CmdDelDevNote (0x07).
//
// Wire contract, grounded in the vendored C++ reference:
//
//   - ADD request: 40-byte AdsAddDeviceNotificationRequest (AmsHeader.h
//     :92-116 — six u32s plus 16 reserved bytes). Only the handle-based
//     index group 0xF005 is served: name-based notification resolves to
//     (0xF005, symbolHandle) client-side (AdsDevice.cpp), so other groups
//     answer ErrInvalidGroup — a deliberate deviation from TwinCAT's
//     SRVNOTSUPP, recorded in the roadmap.
//   - ADD response: exactly 8 bytes {Result, hNotify}. The client declares
//     a 4-byte buffer and ReceiveFrame bounds the payload to
//     sizeof(AoEResponseHeader) + bufferLength = 8 (AmsConnection.cpp
//     :317-332); the handle is read from the buffer only when Result is 0
//     (AmsRouter.cpp:262-264). Failures answer the 4-byte {Result} shape.
//   - DEL request: 4 bytes {hNotify}; response: 4 bytes {Result}. Unknown
//     handle: ErrNotifyHandleInvalid (0x0714).
//   - Push: cmdId 0x08, payload a stamp stream encoded by
//     ads.EncodeDevNotePush — the client prepends the AoE header length in
//     front of the payload and its dispatcher requires the first payload
//     u32 to equal len(payload)-4 (NotificationDispatcher.cpp:56-105,
//     AmsConnection.cpp:354-392). The dispatcher looks the ring up by
//     {TargetPort, SourceNetId+SourcePort} (AmsConnection.cpp:356-357), so
//     the push is addressed to the ADD request's source addr and stamped
//     with the server identity; the router restores the client's claimed
//     port on the way back (router deliverPush).
//   - StateFlags on a push: the client classifies 0x08 by cmdId before any
//     state-flag handling (AmsConnection.cpp:426-429), so the value is
//     free; StateFlagRequest matches the server-initiated direction.
//   - A sample's size must not exceed the cbLength the client declared
//     (NotificationDispatcher.cpp:156-164 aborts the stream otherwise), so
//     ADD is rejected with ErrInvalidWatchSize (0x0717) when cbLength is
//     smaller than the symbol, and the full symbol value is always pushed.
//
// Trans modes: SERVERCYCLE (3) and SERVERONCHA (4) only; anything else is
// ErrTransModeNotSupported (0x0713). MaxDelay is a client-side hint and
// ignored; in ONCHA mode the request's union field is a change filter
// (AdsNotificationAttrib, AdsDef.h:386) — any change triggers, the filter
// is ignored. Cycle-mode CycleTime is floored at minCycleTime (1ms): below
// the floor the ADD is rejected with ErrDeviceInvalidParam.
//
// Concurrency: one lazy ticker goroutine per cycle-mode notification (the
// roadmap's sole server-goroutine exception, scoped to the cycle ticker);
// ONCHA pushes run on the writer's goroutine. All frames on the router conn
// — Serve's responses and every push — serialize through connW. Lock order:
// notifyMu → table.mu; connW.mu is taken only after both are released.

// minCycleTime is the smallest accepted cycle period in 100ns units (1ms).
// Cycle-mode ADDs below the floor are rejected with ErrDeviceInvalidParam:
// a sub-millisecond ticker (cycleTime=1 is 100ns) can exhaust CPU and flood
// the wire, and no AdsLib client asks for anything that fast.
const minCycleTime = 10000

// notification is one registered device notification. Fields are immutable
// after registration except lastValue (ONCHA bookkeeping, notifyMu) and the
// ticker/done pair (set once at ADD, closed at DEL or Serve exit).
type notification struct {
	handle       uint32   // hNotify: non-zero, unique among live notifications
	symbolName   string   // watched symbol (for ONCHA change matching)
	symbolHandle uint32   // symbol handle: re-reads the current value by it
	transMode    uint32   // ads.TransServerCycle or ads.TransServerOnCha
	cycleTime    uint32   // push interval in 100ns units (cycle mode only)
	target       ads.Addr // push destination: the ADD request's source addr
	lastValue    []byte   // value of the last push (ONCHA change guard)
	ticker       *time.Ticker
	done         chan struct{}
}

// stop halts the cycle ticker. Safe to call twice; the caller must hold
// notifyMu so a notification is stopped exactly once (DEL removes it from
// the registry first, Serve teardown clears the whole registry).
func (n *notification) stop() {
	if n.ticker != nil {
		n.ticker.Stop()
		close(n.done)
		n.ticker = nil
	}
}

// connWriter serializes frame writes on the server's single router
// connection: Serve's response loop and the notification tickers all write
// through it, so frames never interleave. The mutex is held across the
// write — that is the point of the serializer — but no server state mutex
// is ever held across it (roadmap concurrency model; the router's amsConn
// does the same, listener.go writeFrame).
type connWriter struct {
	conn net.Conn
	mu   sync.Mutex
}

// write serializes one frame and writes it to the conn. EncodeFrame does
// not rewrite the header Length, so callers must keep it in sync.
func (w *connWriter) write(hdr ads.Header, payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.conn.Write(ads.EncodeFrame(hdr, payload))
	return err
}

// filetimeEpoch is the FILETIME offset: 100ns ticks between 1601-01-01 and
// 1970-01-01. Push timestamps are FILETIMEs (AdsNotificationHeader
// .nTimeStamp, AdsDef.h:412).
const filetimeEpoch = 116444736000000000

// filetimeNow returns the current time as a FILETIME.
func filetimeNow() uint64 {
	return uint64(time.Now().UnixNano()/100) + filetimeEpoch
}

// handleAddDevNote serves CmdAddDevNote: validate the request, register the
// notification, start the cycle ticker when asked, answer the 8-byte
// {Result, hNotify} shape. src is the ADD request's source address — the
// router-internal port of the client conn (dispatchLocalForwarded
// overwrites the client's claimed port with it) — and becomes the push
// target; the router restores the claimed port when it delivers the push.
func (s *Server) handleAddDevNote(a *zalloc.Arena, src ads.Addr, payload []byte) []byte {
	req, err := parseAddDevNote(payload)
	if err != nil {
		return resultPayload(a, errorCode(err))
	}
	if req.TransMode != ads.TransServerCycle && req.TransMode != ads.TransServerOnCha {
		return resultPayload(a, uint32(ads.ErrTransModeNotSupported.Code))
	}
	if req.IGroup != ads.IGrpSymValByHnd {
		return resultPayload(a, uint32(ads.ErrInvalidGroup.Code))
	}
	sym, err := s.table.GetByHandle(req.IOffset)
	if err != nil {
		return resultPayload(a, errorCode(err))
	}
	// The client's dispatcher aborts the push stream when a sample exceeds
	// the declared cbLength (NotificationDispatcher.cpp:156-164), so a
	// watch smaller than the symbol can never be served faithfully.
	if req.CbSample < uint32(len(sym.Value)) {
		return resultPayload(a, uint32(ads.ErrInvalidWatchSize.Code))
	}
	if req.TransMode == ads.TransServerCycle && req.CycleTime < minCycleTime {
		return resultPayload(a, uint32(ads.ErrDeviceInvalidParam.Code))
	}

	s.notifyMu.Lock()
	// Pushes need the router conn Serve registered. The in-process router
	// path (handler != nil) has no conn, so ADD fails there — documented
	// in the roadmap; TwinCAT's equivalent is a server-side connection
	// check with its own error code.
	if s.connW == nil {
		s.notifyMu.Unlock()
		return resultPayload(a, uint32(ads.ErrNotifyClientUnknown.Code))
	}
	h := s.nextNotify + 1
	if h == 0 { // wrapped: 0 is never a valid hNotify
		h = 1
	}
	s.nextNotify = h
	n := &notification{
		handle:       h,
		symbolName:   sym.Name,
		symbolHandle: sym.Handle,
		transMode:    req.TransMode,
		cycleTime:    req.CycleTime,
		target:       src,
		lastValue:    append(make([]byte, 0, len(sym.Value)), sym.Value...),
	}
	s.notifies[h] = n
	if n.transMode == ads.TransServerCycle {
		// Start the ticker under notifyMu: DEL and Serve teardown stop
		// tickers under the same mutex, so starting it here guarantees a
		// registry-visible notification already owns its ticker — a
		// concurrent DEL can never stop a ticker that does not exist
		// yet. Spawning the goroutine under the mutex is fine; it only
		// blocks on notifyMu in its first push.
		s.startCycleTicker(n)
	}
	s.notifyMu.Unlock()

	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[4:8], h) // Result stays 0
	return b
}

// handleDelDevNote serves CmdDelDevNote: remove the notification, halt its
// ticker, answer the 4-byte {Result} shape. An unknown handle is
// ErrNotifyHandleInvalid. Ownership is not checked: handles are unique
// server-wide (one allocation counter), so a handle identifies its
// notification unambiguously no matter which client asks.
func (s *Server) handleDelDevNote(a *zalloc.Arena, payload []byte) []byte {
	if len(payload) < 4 {
		return resultPayload(a, uint32(ads.ErrDeviceInvalidParam.Code))
	}
	h := binary.LittleEndian.Uint32(payload[0:4])
	s.notifyMu.Lock()
	n, ok := s.notifies[h]
	if ok {
		delete(s.notifies, h)
		n.stop()
	}
	s.notifyMu.Unlock()
	if !ok {
		return resultPayload(a, uint32(ads.ErrNotifyHandleInvalid.Code))
	}
	return resultPayload(a, 0)
}

// parseAddDevNote parses the 40-byte AdsAddDeviceNotificationRequest
// (AmsHeader.h:92-116). Reserved bytes and MaxDelay are not inspected.
func parseAddDevNote(payload []byte) (ads.AddDevNoteRequest, error) {
	if len(payload) < 40 {
		return ads.AddDevNoteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code,
				"add notification: payload shorter than 40 bytes")
	}
	return ads.AddDevNoteRequest{
		IGroup:    binary.LittleEndian.Uint32(payload[0:4]),
		IOffset:   binary.LittleEndian.Uint32(payload[4:8]),
		CbSample:  binary.LittleEndian.Uint32(payload[8:12]),
		TransMode: binary.LittleEndian.Uint32(payload[12:16]),
		MaxDelay:  binary.LittleEndian.Uint32(payload[16:20]),
		CycleTime: binary.LittleEndian.Uint32(payload[20:24]),
	}, nil
}

// startCycleTicker creates the notification's ticker and launches its
// goroutine — the roadmap's sole server-goroutine exception. The caller
// must hold notifyMu (handleAddDevNote does), so the ticker is owned by
// the registry before any DEL or teardown can observe the notification.
// The ticker is handed to the goroutine as an argument: the goroutine
// never reads n.ticker again, so stop() niling it races nothing.
func (s *Server) startCycleTicker(n *notification) {
	n.ticker = time.NewTicker(time.Duration(n.cycleTime) * 100 * time.Nanosecond)
	n.done = make(chan struct{})
	go s.runCycleNotifier(n, n.ticker)
}

// runCycleNotifier pushes the current symbol value on every tick until the
// notification is stopped (done closed). The ticker is a parameter, not
// read from n, for the race-free handoff above. A read failure skips the
// tick: handles are stable in v1 (no removal), so this is defensive only.
func (s *Server) runCycleNotifier(n *notification, ticker *time.Ticker) {
	for {
		select {
		case <-n.done:
			return
		case <-ticker.C:
			sym, err := s.table.GetByHandle(n.symbolHandle)
			if err != nil {
				continue
			}
			s.pushSample(n.target, n.handle, sym.Value)
		}
	}
}

// notifyChanged triggers the ONCHA notifications watching name after a
// write changed the symbol's value: every notification whose last pushed
// value differs pushes the captured new value. Called on the writer's
// goroutine (the request path), never from a ticker.
func (s *Server) notifyChanged(name string, value []byte) {
	type send struct {
		target ads.Addr
		handle uint32
	}
	var sends []send
	s.notifyMu.Lock()
	for _, n := range s.notifies {
		if n.symbolName != name || n.transMode != ads.TransServerOnCha {
			continue
		}
		if bytes.Equal(n.lastValue, value) {
			continue // nothing changed for this notification
		}
		n.lastValue = append(make([]byte, 0, len(value)), value...)
		sends = append(sends, send{target: n.target, handle: n.handle})
	}
	s.notifyMu.Unlock()
	// Pushes run after every state mutex is released (lock order).
	for _, p := range sends {
		s.pushSample(p.target, p.handle, value)
	}
}

// pushSample builds and writes one single-sample push frame to target.
// connW is read under notifyMu: Serve teardown nils it, and a push racing
// the teardown either writes to the dying conn (error ignored — Serve is
// about to return) or skips.
func (s *Server) pushSample(target ads.Addr, handle uint32, value []byte) {
	s.notifyMu.Lock()
	w := s.connW
	s.notifyMu.Unlock()
	if w == nil {
		return
	}
	s.mu.Lock()
	netId, port := s.netId, s.port
	s.mu.Unlock()

	payload := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: filetimeNow(),
		Samples:   []ads.DevNoteSample{{Handle: handle, Data: value}},
	}})
	hdr := ads.Header{
		TargetNetId: netId,       // the router's NetId: the push stays local
		TargetPort:  target.Port, // the client's router-internal port
		SourceNetId: netId,       // server identity: the client's dispatcher
		SourcePort:  port,        // key is {TargetPort, SourceNetId+Port}
		CmdId:       ads.CmdDevNote,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)), // EncodeFrame does not rewrite it
		InvokeId:    s.pushInvokeID.Add(1),
	}
	if err := w.write(hdr, payload); err != nil {
		// The router conn is gone; Serve will notice and tear every
		// notification down. Dropping this push is correct.
		_ = err
	}
}

// stopNotifications tears down the whole notification registry: cycle
// tickers halted, registry cleared, connW detached. Serve calls it when it
// exits — the conn is gone, so pushes can no longer reach any client, and
// a later ADD must fail with ErrNotifyClientUnknown instead of pushing into
// a dead conn.
func (s *Server) stopNotifications() {
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	for _, n := range s.notifies {
		n.stop()
	}
	s.notifies = make(map[uint32]*notification)
	s.connW = nil
}
