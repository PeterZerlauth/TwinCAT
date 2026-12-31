package client

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// reconfigPoll is the state poll interval Reconfig uses
// while the device restarts. The C++ reference polls at
// 1 s; the Go server restarts synchronously, so poll
// faster.
const reconfigPoll = 100 * time.Millisecond

// sysServStateSize is the packed AdsSysServState size.
const sysServStateSize = 16

// Reconfig restarts the target device (ADS RECONFIG)
// and waits until it reports CONFIG with a bumped
// restart counter, mirroring the C++
// SysServAccess::Reconfig. Connection-level write
// failures are tolerated (a restarting device may drop
// them); device errors are returned. timeout must be
// positive; expiry returns ads.ErrDeviceTimeout.
func (c *Client) Reconfig(timeout time.Duration) error {
	if timeout <= 0 {
		return fmt.Errorf("client: non-positive reconfig timeout %s", timeout)
	}
	blob, err := c.Read(ads.IGrpSysServState, 0, sysServStateSize)
	if err != nil {
		return err
	}
	if len(blob) < sysServStateSize {
		return ads.Check(ads.ErrInvalidData.Code, "client.Reconfig")
	}
	devState := binary.LittleEndian.Uint16(blob[2:4])
	oldCounter := sysServRestartCounter(blob)

	// The device may drop the connection while it
	// restarts; only device-level errors are fatal here.
	if err := c.WriteControl(ads.StateReconfig, devState, nil); err != nil {
		if !reconfigTransientErr(err) {
			return err
		}
	}

	deadline := time.Now().Add(timeout)
	changed := false
	for time.Now().Before(deadline) {
		blob, err := c.Read(ads.IGrpSysServState, 0, sysServStateSize)
		if err == nil && len(blob) >= sysServStateSize {
			if !changed && sysServRestartCounter(blob) != oldCounter {
				changed = true
			}
			if changed && binary.LittleEndian.Uint16(blob[0:2]) == ads.StateConfig {
				return nil
			}
		}
		time.Sleep(reconfigPoll)
	}
	return ads.ErrDeviceTimeout
}

// sysServRestartCounter extracts the restart counter
// from a packed AdsSysServState blob: bits 8..11 of the
// flags field (C++ AdsSysServState::restartCounter).
func sysServRestartCounter(blob []byte) uint16 {
	return binary.LittleEndian.Uint16(blob[12:14]) >> 8 & 0xF
}

// reconfigTransientErr reports whether err is a
// connection-level failure a restarting device may
// cause — the Go analog of the C++ reference tolerating
// AdsError 1861 and socket error 26 around SetState.
func reconfigTransientErr(err error) bool {
	if errors.Is(err, ads.ErrSyncTimeout) ||
		errors.Is(err, ads.ErrClosed) ||
		errors.Is(err, ads.ErrNotConnected) ||
		errors.Is(err, io.ErrShortWrite) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}
