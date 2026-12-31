package router

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/logging"
)

// TestConfigListenerToggles: the three DisableAds* JSON
// keys parse and AmsRouter__* env vars override them.
func TestConfigListenerToggles(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{"AmsRouter":{` +
		`"DisableAdsTcpListening":true,"DisableAdsDiscovery":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AmsRouter.DisableAdsTcpListening || !cfg.AmsRouter.DisableAdsDiscovery {
		t.Errorf("toggles = tcp:%v udp:%v, want both true",
			cfg.AmsRouter.DisableAdsTcpListening, cfg.AmsRouter.DisableAdsDiscovery)
	}
	if cfg.AmsRouter.DisableAdsTlsListening {
		t.Error("DisableAdsTlsListening = true, want false")
	}

	// Env overrides win over the JSON.
	t.Setenv("AmsRouter__DisableAdsTcpListening", "false")
	t.Setenv("AmsRouter__DisableAdsTlsListening", "true")
	cfg, err = ParseConfig([]byte(`{"AmsRouter":{"DisableAdsTcpListening":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AmsRouter.DisableAdsTcpListening {
		t.Error("env override did not clear DisableAdsTcpListening")
	}
	if !cfg.AmsRouter.DisableAdsTlsListening {
		t.Error("env override did not set DisableAdsTlsListening")
	}

	// A malformed bool value is rejected.
	t.Setenv("AmsRouter__DisableAdsDiscovery", "maybe")
	if _, err := ParseConfig([]byte(`{}`)); err == nil {
		t.Fatal("malformed env bool: want error, got nil")
	}
}

// TestConfigListenerToggleConflict: DisableAdsTlsListening
// with AllowUnsecureAds=false would serve nothing.
func TestConfigListenerToggleConflict(t *testing.T) {
	cfgJSON := `{"AmsRouter":{` +
		`"AllowUnsecureAds":false,"DisableAdsTlsListening":true,` +
		`"Tls":{"Mode":"SelfSigned","Fingerprint":"` + strings.Repeat("ab", 32) + `"}}}`
	_, err := ParseConfig([]byte(cfgJSON))
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("err = %v, want the DisableAdsTlsListening conflict", err)
	}
}

// writeRouterConfig writes cfg to a temp config.json.
func writeRouterConfig(t *testing.T, cfg string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRouterDisableTcpListening: the toggle skips the
// plain AMS port; the Secure ADS port still serves.
func TestRouterDisableTcpListening(t *testing.T) {
	tcpPort := freePort(t)
	tlsPort := freePort(t)
	pfx, err := filepath.Abs(filepath.Join("testdata", "test.p12"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"AmsRouter":{`+
		`"DisableAdsTcpListening":true,`+
		`"TcpPort":%d,"TlsPort":%d,`+
		`"Tls":{"Mode":"SelfSigned","Fingerprint":"%s",`+
		`"PfxFile":%q,"PfxPassword":"testpw"}}}`,
		tcpPort, tlsPort, strings.Repeat("ab", 32), pfx)
	r, err := NewRouter(writeRouterConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	// The Secure ADS port accepts TCP connections.
	tlsConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tlsPort))
	if err != nil {
		t.Errorf("TLS port refused: %v", err)
	} else {
		_ = tlsConn.Close()
	}
	// The plain AMS port must be refused.
	plainConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tcpPort))
	if err == nil {
		_ = plainConn.Close()
		t.Error("plain AMS port accepted with DisableAdsTcpListening")
	}

	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	r.Wait() // the headless path keeps Wait working
}

// TestRouterDisableTlsListening: the toggle skips the
// TLS port; the plain listener still serves.
func TestRouterDisableTlsListening(t *testing.T) {
	tcpPort := freePort(t)
	tlsPort := freePort(t)
	pfx, err := filepath.Abs(filepath.Join("testdata", "test.p12"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"AmsRouter":{`+
		`"DisableAdsTlsListening":true,`+
		`"TcpPort":%d,"TlsPort":%d,`+
		`"Tls":{"Mode":"SelfSigned","Fingerprint":"%s",`+
		`"PfxFile":%q,"PfxPassword":"testpw"}}}`,
		tcpPort, tlsPort, strings.Repeat("ab", 32), pfx)
	r, err := NewRouter(writeRouterConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	// The TLS port must be refused.
	tlsConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tlsPort))
	if err == nil {
		_ = tlsConn.Close()
		t.Error("TLS port accepted with DisableAdsTlsListening")
	}
	// The plain listener serves a PortConnect handshake.
	cli, port := openClientPort(t, r)
	if port == 0 {
		t.Fatal("no client port allocated")
	}
	_ = cli.Close()
}

// TestRouterDisableDiscovery: the toggle suppresses the
// UDP listener even with UdpPort configured or EnableUDP
// called; without it the listener binds.
func TestRouterDisableDiscovery(t *testing.T) {
	udpPort := freePort(t)

	// Config UdpPort + toggle: no listener.
	cfg := fmt.Sprintf(`{"AmsRouter":{"UdpPort":%d,"DisableAdsDiscovery":true}}`, udpPort)
	r, err := NewRouter(writeRouterConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	if addr := r.UDPAddress(); addr != "" {
		t.Errorf("UDPAddress() = %q, want empty (disabled)", addr)
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}

	// The toggle also beats a programmatic EnableUDP.
	r2 := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r2.disableDiscovery = true
	r2.EnableUDP(fmt.Sprintf("127.0.0.1:%d", udpPort))
	if err := r2.Start(); err != nil {
		t.Fatal(err)
	}
	if addr := r2.UDPAddress(); addr != "" {
		t.Errorf("UDPAddress() = %q, want empty (toggle beats EnableUDP)", addr)
	}
	if err := r2.Stop(); err != nil {
		t.Fatal(err)
	}

	// Control: without the toggle the listener binds.
	cfg2 := fmt.Sprintf(`{"AmsRouter":{"UdpPort":%d}}`, udpPort)
	r3, err := NewRouter(writeRouterConfig(t, cfg2))
	if err != nil {
		t.Fatal(err)
	}
	if err := r3.Start(); err != nil {
		t.Fatal(err)
	}
	if r3.UDPAddress() == "" {
		t.Error("UDP listener not bound without the toggle")
	}
	if err := r3.Stop(); err != nil {
		t.Fatal(err)
	}
}

// TestRouterNoListenerWarning: a router with all three
// listeners disabled warns at Start.
func TestRouterNoListenerWarning(t *testing.T) {
	var buf syncBuf
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.disableTcp = true
	r.disableTls = true
	r.disableDiscovery = true
	r.log = logging.NewWriter(&buf, slog.LevelDebug)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	buf.WaitFor(t, "no listener will bind")
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
}

// TestConfigInfoTogglesAndUnidirectional: the startup
// snapshot carries the toggles and route flag.
func TestConfigInfoTogglesAndUnidirectional(t *testing.T) {
	cfgJSON := `{"AmsRouter":{` +
		`"DisableAdsTcpListening":true,"DisableAdsDiscovery":true,` +
		`"RemoteConnections":[{"Name":"plc","Address":"127.0.0.1:1",` +
		`"NetId":"192.168.1.21.1.1","Type":"TCP_IP","Unidirectional":true}]}}`
	r, err := NewRouter(writeRouterConfig(t, cfgJSON))
	if err != nil {
		t.Fatal(err)
	}
	info := r.ConfigInfo()
	if !info.DisableTcp {
		t.Error("DisableTcp = false, want true")
	}
	if info.DisableTls {
		t.Error("DisableTls = true, want false")
	}
	if !info.DisableUdp {
		t.Error("DisableUdp = false, want true")
	}
	if len(info.Routes) != 1 {
		t.Fatalf("routes = %d, want 1", len(info.Routes))
	}
	if !info.Routes[0].Unidirectional {
		t.Error("Routes[0].Unidirectional = false, want true")
	}
}
