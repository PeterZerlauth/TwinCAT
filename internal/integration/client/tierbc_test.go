// End-to-end Tier B/C tests: Go client → Go router →
// Go server for the synthetic TwinCAT services (rtime,
// license, dc-diag, EtherCAT, PCI scan).
package integration

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// TestRTimeEndToEnd walks the rtime surface: settings,
// latency reads, the persistent reset and the shared-core
// configuration guards.
func TestRTimeEndToEnd(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	s, err := c.ReadRTimeCpuSettings()
	if err != nil {
		t.Fatalf("ReadRTimeCpuSettings: %v", err)
	}
	want := client.RTimeCpuSettings{WinCPUs: 15, NonWinCPUs: 1,
		AffinityMask: 0xffff, RtCpus: 1, CpuType: 0, CpuFamily: 6, CpuFreq: 2611}
	if s != want {
		t.Errorf("settings = %+v, want %+v", s, want)
	}

	// Synthetic latency: current 800+50*cpu, max 1200+50*cpu.
	l, err := c.ReadRTimeLatency(ads.RTimeOffLatencyRead, 3)
	if err != nil {
		t.Fatalf("ReadRTimeLatency: %v", err)
	}
	if l != (client.RTimeCpuLatency{Current: 950, Maximum: 1350, Limit: 100000}) {
		t.Errorf("latency cpu 3 = %+v, want {950 1350 100000}", l)
	}

	// The reset zeroes the maximum and persists.
	l, err = c.ReadRTimeLatency(ads.RTimeOffLatencyReset, 5)
	if err != nil {
		t.Fatalf("ReadRTimeLatency reset: %v", err)
	}
	if l != (client.RTimeCpuLatency{Current: 1050, Maximum: 0, Limit: 100000}) {
		t.Errorf("latency after reset = %+v, want {1050 0 100000}", l)
	}
	l, err = c.ReadRTimeLatency(ads.RTimeOffLatencyRead, 5)
	if err != nil {
		t.Fatalf("ReadRTimeLatency after reset: %v", err)
	}
	if l.Maximum != 0 {
		t.Errorf("maximum after reset = %d, want 0 (persisted)", l.Maximum)
	}
	l, err = c.ReadRTimeLatency(ads.RTimeOffLatencyRead, 3)
	if err != nil {
		t.Fatalf("ReadRTimeLatency cpu 3 again: %v", err)
	}
	if l.Maximum != 1350 {
		t.Errorf("cpu 3 maximum = %d, want 1350 (untouched)", l.Maximum)
	}

	// The EXISTS guards: the current configuration and a
	// full reset both report ErrDeviceExists.
	if err := c.SetSharedCores(15); !errors.Is(err, ads.ErrDeviceExists) {
		t.Errorf("SetSharedCores(15): err = %v, want ErrDeviceExists", err)
	}
	if err := c.SetSharedCores(0xFFFFFFFF); err != nil {
		t.Errorf("SetSharedCores(reset): %v", err)
	}
	if err := c.SetSharedCores(8); err != nil {
		t.Errorf("SetSharedCores(8): %v", err)
	}
}

// TestLicenseEndToEnd walks the license surface: the
// stub answers zeros and an empty list.
func TestLicenseEndToEnd(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	id, err := c.LicensePlatformID()
	if err != nil || id != 0 {
		t.Errorf("LicensePlatformID = %#x, %v; want 0", id, err)
	}
	sys, err := c.LicenseSystemID()
	if err != nil {
		t.Fatalf("LicenseSystemID: %v", err)
	}
	for i, b := range sys {
		if b != 0 {
			t.Errorf("system id byte %d = %d, want 0", i, b)
		}
	}
	vol, err := c.LicenseVolumeNo()
	if err != nil || vol != 0 {
		t.Errorf("LicenseVolumeNo = %d, %v; want 0", vol, err)
	}
	infos, err := c.LicenseOnlineInfo()
	if err != nil || len(infos) != 0 {
		t.Errorf("LicenseOnlineInfo = %+v, %v; want empty", infos, err)
	}
	name, err := c.LicenseName([16]byte{})
	if err != nil || name != "" {
		t.Errorf("LicenseName = %q, %v; want empty", name, err)
	}
	order, err := c.LicenseOrderNo([16]byte{})
	if err != nil || order != "" {
		t.Errorf("LicenseOrderNo = %q, %v; want empty", order, err)
	}
}

// TestTierCEndToEnd walks the dc-diag, EtherCAT and PCI
// scan surface: commands accepted, synthetic zero data.
func TestTierCEndToEnd(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	st, err := c.ReadDcStat()
	if err != nil {
		t.Fatalf("ReadDcStat: %v", err)
	}
	if st != (client.DcStat{}) {
		t.Errorf("dc stat = %+v, want the zero table", st)
	}
	for _, off := range []uint32{ads.DcStatOffClear, ads.DcStatOffActivate, ads.DcStatOffDeactivate} {
		if err := c.DcStatCommand(off); err != nil {
			t.Errorf("DcStatCommand(%d): %v", off, err)
		}
	}
	if err := c.DcStatCommand(7); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("DcStatCommand(7): err = %v, want ErrDeviceInvalidParam", err)
	}

	masters, err := c.ListECatMasters()
	if err != nil || len(masters) != 0 {
		t.Errorf("ListECatMasters = %+v, %v; want empty", masters, err)
	}
	slaves, err := c.ReadECatSlaves()
	if err != nil || len(slaves) != 0 {
		t.Errorf("ReadECatSlaves = %+v, %v; want empty", slaves, err)
	}

	devices, err := c.PciScan(0x1234)
	if err != nil || len(devices) != 0 {
		t.Errorf("PciScan = %+v, %v; want empty (synthetic scan)", devices, err)
	}
}
