package server

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Device notifications: ADD (0x06) registers a watch,
// DEL (0x07) cancels; pushes ride cmdId 0x08.

// minCycleTime is the smallest accepted cycle period
// in 100ns units (1ms); below it ADD is rejected.
const minCycleTime = 10000

// notification is one registered device notification.
// Immutable after registration except lastValue.
type notification struct {
	handle       uint32        // hNotify: non-zero, unique among live notifications
	symbolName   string        // watched symbol (for ONCHA change matching)
	symbolHandle uint32        // symbol handle: re-reads the current value by it
	raw          bool          // watches (iGroup, iOffset), not a symbol handle
	iGroup       uint32        // raw watch: the watched index group
	iOffset      uint32        // raw watch: the watched index offset
	cbSample     uint32        // raw watch: re-read size in bytes
	transMode    ads.TransMode // TransServerCycle or TransServerOnCha
	cycleTime    uint32        // push interval in 100ns units (cycle mode only)
	target       ads.Address   // push destination: the ADD request's source addr
	lastValue    []byte        // value of the last push (ONCHA change guard)
	ticker       *time.Ticker
	done         chan struct{}
}

// stop halts the cycle ticker; safe to call twice.
// The caller must hold notifyMu.
func (n *notification) stop() {
	if n.ticker != nil {
		n.ticker.Stop()
		close(n.done)
		n.ticker = nil
	}
}

// connWriter serializes frame writes on the conn.
// No server state mutex is held across the write.
type connWriter struct {
	conn net.Conn
	mu   sync.Mutex
}

// write serializes one frame to the conn.
// EncodeFrame does not rewrite the header Length.
func (w *connWriter) write(hdr ads.Header, payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.conn.Write(ads.EncodeFrame(hdr, payload))
	return err
}

// filetimeEpoch is the 100ns-tick offset between
// 1601-01-01 and 1970-01-01 (FILETIME epoch).
const filetimeEpoch = 116444736000000000

// filetimeNow returns the current time as a FILETIME.
func filetimeNow() uint64 {
	return uint64(time.Now().UnixNano()/100) + filetimeEpoch
}

// handleAddDevNote serves CmdAddDevNote.
// The 8-byte response carries {Result, hNotify}.
func (s *Server) handleAddDevNote(src ads.Address, payload []byte) []byte {
	req, err := parseAddDevNote(payload)
	if err != nil {
		return s.resultPayload(ads.ErrorCode(err))
	}
	mode := ads.TransMode(req.TransMode)
	if mode != ads.TransServerCycle && mode != ads.TransServerOnCha {
		return s.resultPayload(ads.ErrTransModeNotSupported.Code)
	}

	// The seed read validates the watch and seeds the
	// ONCHA change guard. Symbol watches resolve by
	// handle; raw watches read the group directly.
	var seed []byte
	var symName string
	var symHandle uint32
	raw := req.IGroup != ads.IGrpSymValByHnd
	if raw {
		data, err := s.readWatched(req.IGroup, req.IOffset, req.CbSample)
		if err != nil {
			return s.resultPayload(ads.ErrorCode(err))
		}
		seed = data
	} else {
		sym, err := s.table.GetByHandle(req.IOffset)
		if err != nil {
			return s.resultPayload(ads.ErrorCode(err))
		}
		// A watch smaller than the symbol is rejected:
		// the client aborts the push stream otherwise.
		if req.CbSample < uint32(len(sym.Value)) {
			return s.resultPayload(ads.ErrInvalidWatchSize.Code)
		}
		seed = sym.Value
		symName, symHandle = sym.Name, sym.Handle
	}
	// Cycle pushes need a real interval; raw ONCHA uses
	// the cycle time as its sampling interval.
	switch {
	case mode == ads.TransServerCycle && req.CycleTime < minCycleTime:
		return s.resultPayload(ads.ErrDeviceInvalidParam.Code)
	case raw && mode == ads.TransServerOnCha &&
		req.CycleTime != 0 && req.CycleTime < minCycleTime:
		return s.resultPayload(ads.ErrDeviceInvalidParam.Code)
	}

	s.notifyMu.Lock()
	// Pushes need the router conn; the in-process
	// path has none, so ADD fails there.
	if s.connW == nil {
		s.notifyMu.Unlock()
		return s.resultPayload(ads.ErrNotifyClientUnknown.Code)
	}
	h := s.nextNotify + 1
	if h == 0 { // wrapped: 0 is never a valid hNotify
		h = 1
	}
	s.nextNotify = h
	n := &notification{
		handle:       h,
		symbolName:   symName,
		symbolHandle: symHandle,
		raw:          raw,
		iGroup:       req.IGroup,
		iOffset:      req.IOffset,
		cbSample:     req.CbSample,
		transMode:    mode,
		cycleTime:    req.CycleTime,
		target:       src,
		lastValue:    append(make([]byte, 0, len(seed)), seed...),
	}
	s.notifies[h] = n
	if mode == ads.TransServerOnCha {
		s.onchaWatchers.Add(1)
		if raw && req.CycleTime == 0 {
			// Event-driven raw watch: writes re-read it.
			s.rawOnchaWatchers.Add(1)
		}
	}
	// Tickers start under notifyMu so they exist before
	// DEL or teardown can see the notification.
	switch {
	case mode == ads.TransServerCycle:
		s.startCycleTicker(n)
	case raw && req.CycleTime > 0:
		// Raw ONCHA sampling: re-read on the ticker and
		// push only on change (AdsDef.h semantics).
		s.startCycleTicker(n)
	}
	s.notifyMu.Unlock()

	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[4:8], h) // Result stays 0
	return b
}

// handleDelDevNote serves CmdDelDevNote.
// An unknown handle is ErrNotifyHandleInvalid.
func (s *Server) handleDelDevNote(payload []byte) []byte {
	if len(payload) < 4 {
		return s.resultPayload(ads.ErrDeviceInvalidParam.Code)
	}
	h := binary.LittleEndian.Uint32(payload[0:4])
	s.notifyMu.Lock()
	n, ok := s.notifies[h]
	if ok {
		delete(s.notifies, h)
		if n.transMode == ads.TransServerOnCha {
			s.onchaWatchers.Add(-1)
			if n.raw && n.cycleTime == 0 {
				s.rawOnchaWatchers.Add(-1)
			}
		}
		n.stop()
	}
	s.notifyMu.Unlock()
	if !ok {
		return s.resultPayload(ads.ErrNotifyHandleInvalid.Code)
	}
	return s.resultPayload(0)
}

// parseAddDevNote parses a 40-byte ADD request.
// Reserved bytes and MaxDelay are not inspected.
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

// startCycleTicker starts the cycle ticker goroutine.
// The caller must hold notifyMu.
func (s *Server) startCycleTicker(n *notification) {
	n.ticker = time.NewTicker(time.Duration(n.cycleTime) * 100 * time.Nanosecond)
	n.done = make(chan struct{})
	go s.runCycleNotifier(n, n.ticker)
}

// runCycleNotifier pushes on every tick until the
// notification is stopped. ONCHA pushes only changes.
func (s *Server) runCycleNotifier(n *notification, ticker *time.Ticker) {
	for {
		select {
		case <-n.done:
			return
		case <-ticker.C:
			data, err := s.watchRead(n)
			if err != nil {
				continue
			}
			if n.transMode == ads.TransServerOnCha && !s.takeChanged(n, data) {
				continue // unchanged since the last sample
			}
			s.pushSample(n.target, n.handle, data)
		}
	}
}

// watchRead re-reads the watched value: the symbol by
// handle, or the raw group via the hook-aware path.
func (s *Server) watchRead(n *notification) ([]byte, error) {
	if n.raw {
		return s.readWatched(n.iGroup, n.iOffset, n.cbSample)
	}
	sym, err := s.table.GetByHandle(n.symbolHandle)
	if err != nil {
		return nil, err
	}
	return sym.Value, nil
}

// takeChanged records data as n's last value and
// reports whether it differs. False if n was deleted.
func (s *Server) takeChanged(n *notification, data []byte) bool {
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	if _, ok := s.notifies[n.handle]; !ok {
		return false // deleted while the value was read
	}
	if bytes.Equal(n.lastValue, data) {
		return false
	}
	n.lastValue = append(make([]byte, 0, len(data)), data...)
	return true
}

// notifyRawChanged re-reads the event-driven ONCHA raw
// watches and pushes the ones whose value changed. It
// runs after every successful write.
func (s *Server) notifyRawChanged() {
	if s.rawOnchaWatchers.Load() == 0 {
		return
	}
	var targets []*notification
	s.notifyMu.Lock()
	for _, n := range s.notifies {
		if n.raw && n.transMode == ads.TransServerOnCha && n.cycleTime == 0 {
			targets = append(targets, n)
		}
	}
	s.notifyMu.Unlock()
	for _, n := range targets {
		data, err := s.watchRead(n)
		if err != nil {
			continue
		}
		if s.takeChanged(n, data) {
			s.pushSample(n.target, n.handle, data)
		}
	}
}

// notifyChanged pushes the new value to ONCHA
// notifications watching name whose value changed.
func (s *Server) notifyChanged(name string, value []byte) {
	// Fast path: zero ONCHA watchers means the scan
	// below would find nothing; skip the mutex too.
	if s.onchaWatchers.Load() == 0 {
		return
	}
	type send struct {
		target ads.Address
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
	// Pushes run only after the state mutexes release.
	for _, p := range sends {
		s.pushSample(p.target, p.handle, value)
	}
}

// pushSample writes one single-sample push frame.
// connW is read under notifyMu; a nil connW skips.
func (s *Server) pushSample(target ads.Address, handle uint32, value []byte) {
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
		// The router conn is gone; Serve will
		// tear notifications down. Drop the push.
		_ = err
	}
}

// stopNotifications tears down the whole registry.
// Serve calls it when it exits; a later ADD fails.
func (s *Server) stopNotifications() {
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	for _, n := range s.notifies {
		n.stop()
	}
	s.notifies = make(map[uint32]*notification)
	s.onchaWatchers.Store(0)
	s.rawOnchaWatchers.Store(0)
	s.connW = nil
}
