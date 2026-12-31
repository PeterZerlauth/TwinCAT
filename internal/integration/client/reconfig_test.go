// End-to-end RECONFIG: Go client → Go router → Go
// server. The device restarts into CONFIG with a bumped
// restart counter, and service continues afterwards.
package integration

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// sysServSnapshot is a parsed packed sysServ state.
type sysServSnapshot struct {
	adsState       uint16
	devState       uint16
	restartCounter uint16
}

// readSysServ reads and parses the 16-byte sysServ state.
func readSysServ(t *testing.T, c *client.Client) sysServSnapshot {
	t.Helper()
	blob, err := c.Read(ads.IGrpSysServState, 0, 16)
	if err != nil {
		t.Fatalf("read sysServ state: %v", err)
	}
	if len(blob) != 16 {
		t.Fatalf("sysServ state = %d bytes, want 16", len(blob))
	}
	return sysServSnapshot{
		adsState:       binary.LittleEndian.Uint16(blob[0:2]),
		devState:       binary.LittleEndian.Uint16(blob[2:4]),
		restartCounter: binary.LittleEndian.Uint16(blob[12:14]) >> 8 & 0xF,
	}
}

// TestClientReconfigEndToEnd walks the full RECONFIG
// path: RUN → RECONFIG write → CONFIG with a bumped
// restart counter, then continued service.
func TestClientReconfigEndToEnd(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	// The registered server runs.
	before := readSysServ(t, c)
	if before.adsState != ads.StateRun {
		t.Fatalf("pre-reconfig adsState = %d, want RUN (%d)",
			before.adsState, ads.StateRun)
	}

	if err := c.Reconfig(5 * time.Second); err != nil {
		t.Fatalf("Reconfig: %v", err)
	}

	after := readSysServ(t, c)
	if after.adsState != ads.StateConfig {
		t.Errorf("post-reconfig adsState = %d, want CONFIG (%d)",
			after.adsState, ads.StateConfig)
	}
	if after.restartCounter != before.restartCounter+1 {
		t.Errorf("restart counter = %d, want %d",
			after.restartCounter, before.restartCounter+1)
	}
	if after.devState != before.devState {
		t.Errorf("devState = %d, want the pre-reconfig %d",
			after.devState, before.devState)
	}

	// The server still serves after the restart.
	v, err := c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("ReadAny after reconfig: %v", err)
	}
	if v != int32(42) {
		t.Errorf("MAIN.nCounter = %v, want 42", v)
	}
}
