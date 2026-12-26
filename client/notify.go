package client

import (
	"encoding/binary"
	"fmt"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Device notifications: Notifications registers a symbol
// watch (0x06); the server pushes samples via 0x08.

// notifyChanBuf is the per-notification channel buffer
// size; a full channel drops the oldest sample.
const notifyChanBuf = 64

// Notifications registers a device notification for name
// and returns its handle plus a sample channel.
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

	// ADD response: {Result, hNotify} on success, the
	// 4-byte {Result} shape on failure.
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
	// Register under notifyMu with the closed check in the
	// same hold, so it is atomic against Close's teardown.
	c.notifyMu.Lock()
	if c.isClosed() {
		c.notifyMu.Unlock()
		return 0, nil, ads.ErrClosed
	}
	c.notifies[h] = ch
	c.notifyMu.Unlock()
	return h, ch, nil
}

// DelNotification cancels the notification with the given
// handle and closes its channel.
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
		// Definitive: the notification is gone either way.
		c.unregNotification(handle)
	}
	if result != 0 {
		return ads.Check(result, "client.DelNotification")
	}
	return nil
}

// dispatchPush demultiplexes one CmdDevNote push to the
// notification channels.
func (c *Client) dispatchPush(payload []byte) {
	push, err := ads.ParseDevNotePush(payload)
	if err != nil {
		return // malformed push: drop
	}
	for _, st := range push.Stamps {
		ts := ads.FiletimeToTime(st.Timestamp)
		for _, s := range st.Samples {
			c.deliverSample(ads.Sample{Timestamp: ts, Handle: s.Handle, Value: s.Data})
		}
	}
}

// deliverSample routes one sample to its channel,
// dropping the oldest when the channel is full.
func (c *Client) deliverSample(s ads.Sample) {
	c.notifyMu.Lock()
	ch, ok := c.notifies[s.Handle]
	if ok {
		select {
		case ch <- s:
		default:
			// Full: drop the oldest, then make room.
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

// unregNotification removes a notification from the
// registry and closes its channel.
func (c *Client) unregNotification(handle uint32) {
	c.notifyMu.Lock()
	if ch, ok := c.notifies[handle]; ok {
		delete(c.notifies, handle)
		close(ch)
	}
	c.notifyMu.Unlock()
}

// closeNotifications closes every live sample channel
// and clears the registry.
func (c *Client) closeNotifications() {
	c.notifyMu.Lock()
	for h, ch := range c.notifies {
		close(ch)
		delete(c.notifies, h)
	}
	c.notifies = make(map[uint32]chan ads.Sample)
	c.notifyMu.Unlock()
}
