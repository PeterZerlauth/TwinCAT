//go:build cxx

// Tier B adstool E2E (tag: cxx): license stub, registry
// and rtime, driven through the real Beckhoff tool. Run:
// go test -tags cxx -count=1 ./internal/integration/adstool/
package integration

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

// ---- license (zero/empty stub) ----

// TestTierBLicenseStub: the license groups answer as a
// stub — platform/system/volume read back zero and the
// online list is empty, so every command exits 0.
func TestTierBLicenseStub(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"platformid", []string{"license", "platformid"}, "0"},
		{"systemid", []string{"license", "systemid"},
			"00000000-0000-0000-0000-000000000000"},
		{"volumeno", []string{"license", "volumeno"}, "0"},
	} {
		args := append([]string{target, "--gw=" + gw}, tc.args...)
		out, errs, err := runAdstool(t, bin, args...)
		if err != nil {
			t.Errorf("%s: %v\n%s", tc.name, err, errs)
			continue
		}
		if got := strings.TrimSpace(out); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}

	// onlineinfo: count 0 → no table, a stderr warning, exit 0.
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"license", "onlineinfo")
	if err != nil {
		t.Errorf("onlineinfo: %v\n%s", err, errs)
	}
	if s := strings.TrimSpace(out); s != "" {
		t.Errorf("onlineinfo stdout = %q, want empty", s)
	}
	if !strings.Contains(errs, "no license available") {
		t.Errorf("onlineinfo: missing 'no license available' warning:\n%s",
			errs)
	}
}

// ---- registry (synthetic in-memory store) ----

// TestTierBRegistryImportExport: import a .reg file, then
// export the key back. Pins the REG_DWORD byte-order
// quirk: the client stores a DWORD little-endian on the
// wire but re-exports it most-significant byte first.
func TestTierBRegistryImportExport(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	const key = `HKEY_LOCAL_MACHINE\Software\Beckhoff\TwinCAT3\Test`
	const reg = "Windows Registry Editor Version 5.00\n" +
		"\n" +
		"[" + key + "]\n" +
		"\"strValue\"=\"hello\"\n" +
		"\"dwordValue\"=dword:0000002a\n"

	_, errs, err := runAdstoolInput(t, bin, reg, target, "--gw="+gw,
		"registry", "import")
	if err != nil {
		t.Fatalf("registry import: %v\n%s", err, errs)
	}

	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"registry", "export", key)
	if err != nil {
		t.Fatalf("registry export: %v\n%s", err, errs)
	}

	for _, want := range []string{
		"Windows Registry Editor Version 5.00",
		"[" + key + "]",
		"\"strValue\"=\"hello\"",
		"\"dwordValue\"=dword:2a000000", // byte-reversal quirk
	} {
		if !strings.Contains(out, want) {
			t.Errorf("export missing %q:\n%s", want, out)
		}
	}
}

// TestTierBRegistryExportMissingKey: exporting a key that
// does not exist yields the header and the bracket line
// only, and still exits 0.
func TestTierBRegistryExportMissingKey(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	const key = `HKEY_LOCAL_MACHINE\Software\DoesNotExist`
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"registry", "export", key)
	if err != nil {
		t.Fatalf("registry export (missing key): %v\n%s", err, errs)
	}
	if !strings.Contains(out, "Windows Registry Editor Version 5.00") {
		t.Errorf("export missing header:\n%s", out)
	}
	if !strings.Contains(out, "["+key+"]") {
		t.Errorf("export missing bracket line:\n%s", out)
	}
}

// TestTierBRegistryExportNeedsHive: the export key must
// carry a hive prefix; without one the client throws
// before any wire traffic and exits non-zero.
func TestTierBRegistryExportNeedsHive(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	_, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"registry", "export", `Software\NoHivePrefix`)
	if err == nil {
		t.Errorf("export without hive prefix: want error, got nil\n"+
			"stderr:\n%s", errs)
		return
	}
	if !strings.Contains(errs, "could not find supported hive") {
		t.Errorf("export without hive: missing hive error on stderr:\n%s",
			errs)
	}
}

// TestTierBRegistryVerify: registry verify is purely
// client-side — it re-renders a .reg from stdin and never
// touches the device.
func TestTierBRegistryVerify(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	const reg = "Windows Registry Editor Version 5.00\n" +
		"\n" +
		`[HKEY_CURRENT_USER\Software\Test]` + "\n" +
		"\"name\"=\"value\"\n"

	out, errs, err := runAdstoolInput(t, bin, reg, target, "--gw="+gw,
		"registry", "verify")
	if err != nil {
		t.Fatalf("registry verify: %v\n%s", err, errs)
	}
	for _, want := range []string{
		"Windows Registry Editor Version 5.00",
		`[HKEY_CURRENT_USER\Software\Test]`,
		"\"name\"=\"value\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("verify missing %q:\n%s", want, out)
		}
	}
}

// ---- rtime (synthetic CPU/latency view) ----

// TestTierBRTimeReadLatency: read-latency prints the CPU
// settings block and one latency line per set affinity
// bit (16 for the synthetic 0xffff mask).
func TestTierBRTimeReadLatency(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"rtime", "read-latency")
	if err != nil {
		t.Fatalf("rtime read-latency: %v\n%s", err, errs)
	}
	for _, want := range []string{
		"RTimeCpuSettings:",
		"nWinCPUs: 15",
		"nNonWinCPUs: 1",
		"dwAffinityMask: 0xffff",
		"nCpuFreq: 2611",
		"0: 800 1200 100000",
		"15: 1550 1950 100000",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("read-latency missing %q:\n%s", want, out)
		}
	}
}

// TestTierBRTimeResetLatency: reset-latency zeroes the
// maximum for every core; a later read shows maximum 0.
func TestTierBRTimeResetLatency(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	_, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"rtime", "reset-latency")
	if err != nil {
		t.Fatalf("rtime reset-latency: %v\n%s", err, errs)
	}

	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"rtime", "read-latency")
	if err != nil {
		t.Fatalf("rtime read-latency after reset: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "0: 800 0 100000") {
		t.Errorf("read after reset missing zeroed maximum (cpu 0):\n%s",
			out)
	}
	if !strings.Contains(out, "15: 1550 0 100000") {
		t.Errorf("read after reset missing zeroed maximum (cpu 15):\n%s",
			out)
	}
}

// TestTierBRTimeSharedCoresAlreadyActive: asking for the
// core count that is already active reports no change and
// exits non-zero (ADSERR_DEVICE_EXISTS).
func TestTierBRTimeSharedCoresAlreadyActive(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	out, _, err := runAdstool(t, bin, target, "--gw="+gw,
		"rtime", "set-shared-cores", "15")
	if err == nil {
		t.Errorf("set-shared-cores 15: want non-zero exit, got 0\n"+
			"stdout:\n%s", out)
	}
	const msg = "Requested shared core configuration already active, " +
		"no change applied."
	if !strings.Contains(out, msg) {
		t.Errorf("set-shared-cores 15: missing 'already active' msg:\n%s",
			out)
	}
}

// dialAndRegister dials the router, registers s and starts
// serving on the connection.
func dialAndRegister(r *router.Router, s *server.Server) error {
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		return err
	}
	if err := s.Register(conn); err != nil {
		_ = conn.Close()
		return err
	}
	go func() { _ = s.Serve(conn) }()
	return nil
}

// startRTimeStack runs a router with two servers: the
// target on adstoolPort and a system-service server on
// port 10000 that RTimeAccess::SetSharedCores writes to.
// It returns the gateway, the target and the system
// server for state assertions.
func startRTimeStack(t *testing.T) (string, string, *server.Server) {
	t.Helper()
	netID, err := ads.ParseNetId(adstoolNetID)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	target := server.NewServer("AdstoolRTimeServer", adstoolPort)
	if err := dialAndRegister(r, target); err != nil {
		t.Fatalf("register target server: %v", err)
	}
	sys := server.NewServer("AdstoolRTimeSysSvc", 10000)
	if err := dialAndRegister(r, sys); err != nil {
		t.Fatalf("register system server: %v", err)
	}
	return r.Address(), fmt.Sprintf("%s:%d", adstoolNetID, adstoolPort), sys
}

// TestTierBRTimeSetSharedCores: set-shared-cores writes
// the count to the system-service port (10000); the Go
// server records it and SharedCores() reads it back.
func TestTierBRTimeSetSharedCores(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, sys := startRTimeStack(t)

	_, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"rtime", "set-shared-cores", "8")
	if err != nil {
		t.Fatalf("rtime set-shared-cores 8: %v\n%s", err, errs)
	}
	if got := sys.SharedCores(); got != 8 {
		t.Errorf("SharedCores = %d, want 8", got)
	}
}
