//go:build cxx

// ads-router binary discovery E2E (tag: cxx): the real
// command-line router, started from a JSON config,
// answers UDP broadcast discovery — probed from Go and
// by the real Beckhoff adstool (GetRemoteAddress).
// Run: go test -tags cxx -count=1 ./internal/integration/adstool/
package integration

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Discovery wire constants (router/udp.go mirrors these).
const (
	binUdpCookie    = 0x71146603 // packet magic
	binSvcDiscovery = 1          // UDP service: SERVERINFO
	binSvcResponse  = 0x80000000 // response flag
	binUdpPort      = 48899      // adstool hard-codes this port
)

// adsRouterBin builds cmd/ads-router on demand and
// returns the binary path (gitignored build output).
func adsRouterBin(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "cmd", "ads-router"))
	if err != nil {
		t.Fatalf("abs cmd dir: %v", err)
	}
	bin := filepath.Join(dir, "ads-router")
	if _, err := os.Stat(bin); err == nil {
		return bin
	}
	cmd := exec.Command("go", "build", "-o", "ads-router", ".")
	cmd.Dir = dir
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build ads-router: %v", err)
	}
	return bin
}

// freeBinPort reserves a TCP port with a probe listener
// and releases it for the router binary to bind.
func freeBinPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe port: %v", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal("probe listener is not TCP")
	}
	port := addr.Port
	if err := ln.Close(); err != nil {
		t.Fatalf("close probe: %v", err)
	}
	return port
}

// discoveryRequest encodes a 24-byte discovery datagram
// the way AdsLib SendRecv does: cookie, id, service,
// then a zero AmsAddr and zero tag count.
func discoveryRequest(reqId uint32) []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:], binUdpCookie)
	binary.LittleEndian.PutUint32(b[4:], reqId)
	binary.LittleEndian.PutUint32(b[8:], binSvcDiscovery)
	return b
}

// probeDiscovery sends one discovery datagram to dst and
// waits up to 500ms for the reply. The connection stays
// unconnected: a socket connected to a broadcast address
// would drop the reply, whose source is the router's
// real interface IP rather than the broadcast peer.
func probeDiscovery(t *testing.T, dst string, reqId uint32) ([]byte, error) {
	t.Helper()
	c, err := net.ListenPacket("udp", "0.0.0.0:0")
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	if err := c.SetDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		return nil, err
	}
	dstAddr, err := net.ResolveUDPAddr("udp", dst)
	if err != nil {
		return nil, err
	}
	if _, err := c.WriteTo(discoveryRequest(reqId), dstAddr); err != nil {
		return nil, err
	}
	buf := make([]byte, 512)
	n, _, err := c.ReadFrom(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// checkDiscoveryReply validates the response envelope
// and the reported NetId against the configured one.
func checkDiscoveryReply(t *testing.T, resp []byte, reqId uint32, want ads.NetId) {
	t.Helper()
	if len(resp) < 24 {
		t.Fatalf("reply length = %d, want >= 24", len(resp))
	}
	if got := binary.LittleEndian.Uint32(resp[0:4]); got != binUdpCookie {
		t.Fatalf("reply cookie = %#x, want %#x", got, binUdpCookie)
	}
	if got := binary.LittleEndian.Uint32(resp[4:8]); got != reqId {
		t.Fatalf("reply requestId = %d, want %d", got, reqId)
	}
	if got := binary.LittleEndian.Uint32(resp[8:12]); got != binSvcDiscovery|binSvcResponse {
		t.Fatalf("reply service = %#x, want %#x", got, binSvcDiscovery|binSvcResponse)
	}
	if got := ads.NetId(resp[12:18]); got != want {
		t.Fatalf("reply netId = %v, want %v", got, want)
	}
}

// TestAdsRouterBinaryDiscovery: the real ads-router
// binary, started from a JSON config with UdpPort,
// answers UDP discovery — unicast, broadcast, and via
// the real Beckhoff adstool netid command.
func TestAdsRouterBinaryDiscovery(t *testing.T) {
	bin := adsRouterBin(t)
	tool := adstoolBin(t)
	wantNetID, err := ads.ParseNetId(adstoolNetID)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}

	// adstool hard-codes UDP 48899 for discovery.
	tcpPort := freeBinPort(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := fmt.Sprintf(`{"AmsRouter":{"Name":"BinDiscoveryE2E",`+
		`"NetId":%q,"TcpPort":%d,"UdpPort":%d}}`,
		adstoolNetID, tcpPort, binUdpPort)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cmd := exec.Command(bin, "-config", cfgPath)
	cmd.Stdout = os.Stderr // keep the test log clean
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ads-router: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	// Wait for the UDP listener: Start binds TCP before
	// UDP, so probe until the binary answers.
	var resp []byte
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err = probeDiscovery(t, "127.0.0.1:48899", 1)
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("router never answered discovery: %v", err)
	}
	checkDiscoveryReply(t, resp, 1, wantNetID)

	// True broadcast: the limited address reaches the
	// 0.0.0.0-bound listener like any LAN search.
	resp, err = probeDiscovery(t, "255.255.255.255:48899", 2)
	if err != nil {
		t.Fatalf("broadcast discovery: %v", err)
	}
	checkDiscoveryReply(t, resp, 2, wantNetID)

	// The real Beckhoff client: adstool netid runs
	// GetRemoteAddress (UDP service 1). Unicast target:
	// AdsLib's UdpSocket lacks SO_BROADCAST, so its
	// sendto to 255.255.255.255 fails with EPERM.
	out, errs, err := runAdstool(t, tool, "127.0.0.1", "netid")
	if err != nil {
		t.Fatalf("adstool netid: %v\n%s", err, errs)
	}
	if !strings.Contains(out, adstoolNetID) {
		t.Errorf("adstool netid = %q, want it to contain %q", out, adstoolNetID)
	}

	// Negative: the Go router advertises no FINGERPRINT
	// tag, so GetRemoteFingerprint fails cleanly.
	_, errs, err = runAdstool(t, tool, "127.0.0.1", "fingerprint")
	if err == nil {
		t.Error("fingerprint: want error, got nil")
	} else if !strings.Contains(errs, "fingerprint") {
		t.Errorf("fingerprint stderr missing 'fingerprint': %q", errs)
	}
}
