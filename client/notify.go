package client

import (
	"encoding/binary"
	"fmt"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Device notifications (roadmap phase 2 — the "explicitly NOT in client/"
// item of client/roadmap.md): Notifications registers interest in one
// symbol with CmdAddDevNote (0x06), the server pushes the symbol's value
// with CmdDevNote (0x08) — periodically in SERVERCYCLE mode or on every
// change in SERVERONCHA mode — and DelNotification cancels with
// CmdDelDevNote (0x07). The server half of the contract lives in
// server/notification.go, which documents the wire shapes.
//
// Push delivery: the readLoop classifies 0x08 by cmdId before response
// handling — the C++ client does the same (standalone/AmsConnection.cpp:
// 426-429) — and dispatchPush demultiplexes each sample to its
// notification channel by the sample's hNotify. Channels are buffered
// (notifyChanBuf); a full channel drops the oldest undelivered sample
// (deliverSample), mirroring the C++ NotificationDispatcher's ring, so a
// slow consumer never blocks the reader. Samples for unknown handles
// (never registered, or already deleted) are dropped, and so are malformed
// pushes — the C++ dispatcher skips malformed notifications the same way.
//
// Registration race: the server starts a cycle ticker before it writes the
// ADD response, so a first cycle push could in theory reach the client
// before Notifications registers its channel and would be dropped. The
// window is microseconds against a cycle time of at least 1ms (the server's
// minCycleTime floor), and ONCHA pushes follow external changes, so no
// sample is lost in practice; AdsLib has the same class of race.
//
// Concurrency: notifyMu guards the hNotify→channel registry. It is a leaf —
// never held across conn I/O or while holding another client mutex. The one
// exception: Notifications reads c.closed under notifyMu (a stateMu read)
// so registration is atomic against Close's teardown; no code path takes
// stateMu before notifyMu, so the nesting cannot deadlock. Channel sends are
// always non-blocking and channels are closed under notifyMu only after
// removal from the registry, so a send can never race a close.

// notifyChanBuf is the per-notification sample channel buffer size. A full
// channel drops the oldest undelivered sample instead of blocking the
// reader (deliverSample's ring semantics).
const notifyChanBuf = 64

// Notifications registers a device notification for the symbol name and
// returns the server-assigned notification handle (hNotify — pass it to
// DelNotification to cancel) and a receive-only channel that carries
// samples until the notification is cancelled or the client is closed (both
// close the channel, so a ranging consumer ends).
//
// transMode is ads.TransServerCycle or ads.TransServerOnCha; cycleTime is
// the push interval for cycle mode, converted to the wire's 100ns units
// (the server rejects anything below its 1ms floor with
// ErrDeviceInvalidParam) and ignored in ONCHA mode, where the field is a
// change filter. Name resolution and sample-size discovery happen up front
// (SymbolInfo: the entry's IOffset is the handle, Size the wire size), so
// the ADD itself is a single round-trip; the size always comes from the
// symbol info because the server rejects an ADD whose declared sample size
// is smaller than the symbol (ErrInvalidWatchSize).
func (c *Client) Notifications(name string, transMode uint32, cycleTime time.Duration) (uint32, <-chan ads.Sample, error) {
	if cycleTime < 0 {
		return 0, nil, fmt.Errorf("client: negative cycle time %s", cycleTime)
	}
	dst, err := c.target()
	if err != nil {
		return 0, nil, err
	}

	info, err := c.SymbolInfo(name)
	if err != nil {
		return 0, nil, err
	}

	req := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd, // the only group the server serves
		IOffset:   info.IOffset,
		CbSample:  info.Size,
		TransMode: transMode,
	}
	if transMode == ads.TransServerCycle {
		req.CycleTime = uint32(cycleTime / (100 * time.Nanosecond))
	}

	// ADD response: 8 bytes {Result, hNotify} on success, the 4-byte
	// {Result} shape on failure (server/notification.go wire contract).
	_, respPayload, err := c.request(dst, ads.CmdAddDevNote, req.Encode())
	if err != nil {
		return 0, nil, err
	}
	if len(respPayload) < 4 {
		return 0, nil, fmt.Errorf("client: short add-notification response: %d bytes", len(respPayload))
	}
	if result := binary.LittleEndian.Uint32(respPayload[0:4]); result != 0 {
		return 0, nil, ads.Check(result, "client.Notifications")
	}
	if len(respPayload) < 8 {
		return 0, nil, fmt.Errorf("client: add-notification response without handle: %d bytes", len(respPayload))
	}
	h := binary.LittleEndian.Uint32(respPayload[4:8])
	if h == 0 {
		return 0, nil, fmt.Errorf("client: zero notification handle in ADD response")
	}

	ch := make(chan ads.Sample, notifyChanBuf)
	// Register under notifyMu with the closed check under the same hold:
	// Close's teardown runs under notifyMu too, so the two serialize —
	// either the channel registers before the sweep (and gets closed by
	// it) or the check here sees closed and bails.
	c.notifyMu.Lock()
	if c.isClosed() {
		c.notifyMu.Unlock()
		return 0, nil, ads.ErrClosed
	}
	c.notifies[h] = ch
	c.notifyMu.Unlock()
	return h, ch, nil
}

// DelNotification cancels the notification with the given handle (the hNotify
// Notifications returned): the server stops pushing and answers a 4-byte
// {Result}; the client then removes the sample channel from its registry and
// closes it, so a consumer ranging over the channel ends. An unknown handle
// answers ErrNotifyHandleInvalid — the channel is closed there too, because
// the server has no such notification either. A transport error or timeout
// leaves the registration intact, so the caller can retry or Close.
func (c *Client) DelNotification(handle uint32) error {
	dst, err := c.target()
	if err != nil {
		return err
	}
	_, respPayload, err := c.request(dst, ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: handle}.Encode())
	if err != nil {
		return err
	}
	if len(respPayload) < 4 {
		return fmt.Errorf("client: short del-notification response: %d bytes", len(respPayload))
	}
	result := binary.LittleEndian.Uint32(respPayload[0:4])
	if result == 0 || result == uint32(ads.ErrNotifyHandleInvalid.Code) {
		// Definitive answer: the notification is gone either way, so the
		// local channel comes down with it.
		c.unregNotification(handle)
	}
	if result != 0 {
		return ads.Check(result, "client.DelNotification")
	}
	return nil
}

// dispatchPush demultiplexes one CmdDevNote push payload to the
// notification channels registered by Notifications. It runs on the readLoop
// goroutine; every send is non-blocking (notifyChanBuf), so a slow consumer
// can never stall the reader.
func (c *Client) dispatchPush(payload []byte) {
	push, err := ads.ParseDevNotePush(payload)
	if err != nil {
		return // malformed push: drop, like the C++ dispatcher's skip
	}
	for _, st := range push.Stamps {
		ts := ads.FiletimeToTime(st.Timestamp)
		for _, s := range st.Samples {
			c.deliverSample(ads.Sample{Timestamp: ts, Handle: s.Handle, Value: s.Data})
		}
	}
}

// deliverSample routes one sample to its notification channel, dropping the
// oldest undelivered sample when the channel is full — the C++
// NotificationDispatcher's ring semantics. The registry is read under
// notifyMu, which DelNotification/Close also hold while removing and closing
// a channel, so a send can never race a close.
func (c *Client) deliverSample(s ads.Sample) {
	c.notifyMu.Lock()
	ch, ok := c.notifies[s.Handle]
	if ok {
		select {
		case ch <- s:
		default:
			// Full: drop the oldest, then make room for the newest.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- s:
			default:
			}
		}
	}
	c.notifyMu.Unlock()
}

// unregNotification removes a notification from the registry and closes its
// channel. Removal and close happen under one notifyMu hold, after which
// deliverSample can no longer find the channel, so the close never races a
// send.
func (c *Client) unregNotification(handle uint32) {
	c.notifyMu.Lock()
	if ch, ok := c.notifies[handle]; ok {
		delete(c.notifies, handle)
		close(ch)
	}
	c.notifyMu.Unlock()
}

// closeNotifications closes every live sample channel and clears the
// registry. Close (and Connect's reset) call it after setting the closed
// flag, so a concurrent Notifications either registered before the sweep
// (its channel is closed here) or sees closed under notifyMu and returns
// ads.ErrClosed.
func (c *Client) closeNotifications() {
	c.notifyMu.Lock()
	for h, ch := range c.notifies {
		close(ch)
		delete(c.notifies, h)
	}
	c.notifies = make(map[uint32]chan ads.Sample)
	c.notifyMu.Unlock()
}
