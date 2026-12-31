package client

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Device notifications: AddNotification and
// AddNotificationByIndex register watches (0x06); the
// server pushes samples via 0x08.

// notifyChanBuf is the per-notification channel buffer
// size; a full channel drops the oldest sample.
const notifyChanBuf = 64

// AddNotification registers a device notification for
// name and returns its handle plus a sample channel.
func (c *Client) AddNotification(
	name string, mode ads.TransMode, cycleTime time.Duration,
) (uint32, <-chan ads.Sample, error) {
	if cycleTime < 0 {
		return 0, nil, fmt.Errorf("client: negative cycle time %s", cycleTime)
	}

	info, err := c.ReadSymbol(name)
	if err != nil {
		return 0, nil, err
	}

	// Event-driven reading registers on 0xF005 with a
	// real handle; the upload's IOffset is an address.
	handle, err := c.CreateHandle(name)
	if err != nil {
		return 0, nil, err
	}

	req := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   handle,
		CbSample:  info.Size,
		TransMode: uint32(mode),
		CycleTime: uint32(cycleTime / (100 * time.Nanosecond)),
	}
	return c.addDevNote(req)
}

// AddNotificationByIndex registers a device notification
// on a raw index group and returns its handle plus a
// sample channel. size is the sample size in bytes.
func (c *Client) AddNotificationByIndex(
	indexGroup, indexOffset uint32, size uint32,
	mode ads.TransMode, cycleTime time.Duration,
) (uint32, <-chan ads.Sample, error) {
	if cycleTime < 0 {
		return 0, nil, fmt.Errorf("client: negative cycle time %s", cycleTime)
	}
	req := ads.AddDevNoteRequest{
		IGroup:    indexGroup,
		IOffset:   indexOffset,
		CbSample:  size,
		TransMode: uint32(mode),
		CycleTime: uint32(cycleTime / (100 * time.Nanosecond)),
	}
	return c.addDevNote(req)
}

// addDevNote sends one ADD request and registers the
// sample channel under the returned handle.
func (c *Client) addDevNote(req ads.AddDevNoteRequest) (uint32, <-chan ads.Sample, error) {
	// ADD response: {Result, hNotify} on success, the
	// 4-byte {Result} shape on failure.
	_, respPayload, err := c.request(ads.CmdAddDevNote, req.Encode())
	if err != nil {
		return 0, nil, err
	}
	if len(respPayload) < 4 {
		return 0, nil, fmt.Errorf("client: short add-notification response: %d bytes", len(respPayload))
	}
	if result := binary.LittleEndian.Uint32(respPayload[0:4]); result != 0 {
		return 0, nil, ads.Check(result, "client.AddNotification")
	}
	if len(respPayload) < 8 {
		return 0, nil, fmt.Errorf("client: add-notification response without handle: %d bytes", len(respPayload))
	}
	h := binary.LittleEndian.Uint32(respPayload[4:8])
	if h == 0 {
		return 0, nil, errors.New("client: zero notification handle in ADD response")
	}

	ch := make(chan ads.Sample, notifyChanBuf)
	// Register with the closed check in one hold,
	// atomic against Close's teardown.
	c.stateMu.Lock()
	if c.isClosed() {
		c.stateMu.Unlock()
		return 0, nil, ads.ErrClosed
	}
	c.notifies[h] = ch
	c.stateMu.Unlock()
	return h, ch, nil
}

// DeleteNotification cancels the notification with the
// given handle and closes its channel.
func (c *Client) DeleteNotification(handle uint32) error {
	_, respPayload, err := c.request(ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: handle}.Encode())
	if err != nil {
		return err
	}
	if len(respPayload) < 4 {
		return fmt.Errorf("client: short del-notification response: %d bytes", len(respPayload))
	}
	result := binary.LittleEndian.Uint32(respPayload[0:4])
	if result == 0 || result == ads.ErrNotifyHandleInvalid.Code {
		// Definitive: the notification is gone either way.
		c.unregNotification(handle)
	}
	if result != 0 {
		return ads.Check(result, "client.DeleteNotification")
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
	c.stateMu.Lock()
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
	c.stateMu.Unlock()
}

// unregNotification removes a notification from the
// registry and closes its channel.
func (c *Client) unregNotification(handle uint32) {
	c.stateMu.Lock()
	if ch, ok := c.notifies[handle]; ok {
		delete(c.notifies, handle)
		close(ch)
	}
	c.stateMu.Unlock()
}

// closeNotifications closes every live sample channel
// and clears the registry.
func (c *Client) closeNotifications() {
	c.stateMu.Lock()
	for h, ch := range c.notifies {
		close(ch)
		delete(c.notifies, h)
	}
	c.notifies = make(map[uint32]chan ads.Sample)
	c.stateMu.Unlock()
}
