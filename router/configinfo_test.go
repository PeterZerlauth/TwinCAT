package router

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// writeInfoConfig writes a config with inbound + route
// TLS and secret fields the snapshot must not leak.
func writeInfoConfig(t *testing.T, dir string) string {
	t.Helper()
	fp := strings.Repeat("ab", 32)
	logFile := filepath.Join(dir, "router.log")
	cfg := fmt.Sprintf(`{"AmsRouter":{
		"Name":"TestRouter","NetId":"192.168.1.20.1.1",
		"TcpPort":48898,"UdpPort":48899,"TlsPort":8016,
		"Logging":{"Level":"Debug","File":%q},
		"Tls":{"Mode":"SelfSigned","Fingerprint":%q,
		       "PfxPassword":"inbound-pfx-secret","Password":"inbound-pass-secret"},
		"RemoteConnections":[
			{"Name":"plain","Address":"192.168.56.1",
			 "NetId":"192.168.56.1.1.1","Type":"TCP_IP"},
			{"Name":"secure","Address":"10.0.0.5",
			 "NetId":"10.0.0.5.1.1","Type":"TCP_IP",
			 "Tls":{"Mode":"SelfSigned","Fingerprint":%q,
			        "PfxPassword":"route-pfx-secret",
				"Username":"u","Password":"route-pass-secret"}}
		]}}`, logFile, fp, fp)
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestConfigInfoSnapshot: NewRouter records the loaded
// config (identity, ports, TLS, logging, routes) without
// any secret material.
func TestConfigInfoSnapshot(t *testing.T) {
	path := writeInfoConfig(t, t.TempDir())
	r, err := NewRouter(path)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	info := r.ConfigInfo()
	if info.Source != path {
		t.Errorf("Source = %q, want %q", info.Source, path)
	}
	if info.Name != "TestRouter" {
		t.Errorf("Name = %q, want TestRouter", info.Name)
	}
	if info.TcpPort != 48898 || info.UdpPort != 48899 || info.TlsPort != 8016 {
		t.Errorf("ports = %d/%d/%d, want 48898/48899/8016",
			info.TcpPort, info.UdpPort, info.TlsPort)
	}
	if info.TlsMode != "SelfSigned" {
		t.Errorf("TlsMode = %q, want SelfSigned", info.TlsMode)
	}
	if info.SecureOnly {
		t.Error("SecureOnly = true, want false")
	}
	if info.LogLevel != "Debug" {
		t.Errorf("LogLevel = %q, want Debug", info.LogLevel)
	}
	if !strings.HasSuffix(info.LogFile, "router.log") {
		t.Errorf("LogFile = %q, want the configured file", info.LogFile)
	}
	if len(info.Routes) != 2 {
		t.Fatalf("len(Routes) = %d, want 2", len(info.Routes))
	}
	plain, secure := info.Routes[0], info.Routes[1]
	if plain.Name != "plain" || plain.NetId != "192.168.56.1.1.1" ||
		plain.Address != "192.168.56.1" || plain.Tls {
		t.Errorf("plain route = %+v", plain)
	}
	if secure.Name != "secure" || secure.NetId != "10.0.0.5.1.1" ||
		secure.Address != "10.0.0.5" || !secure.Tls {
		t.Errorf("secure route = %+v", secure)
	}
	dump := fmt.Sprintf("%+v", info)
	for _, secret := range []string{
		"inbound-pfx-secret", "inbound-pass-secret",
		"route-pfx-secret", "route-pass-secret",
	} {
		if strings.Contains(dump, secret) {
			t.Errorf("ConfigInfo leaks %q: %s", secret, dump)
		}
	}
}

// TestConfigInfoZeroConfig: a missing config file yields
// the zero-config snapshot: no source, hostname name,
// default ports, no routes.
func TestConfigInfoZeroConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	r, err := NewRouter(missing)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	info := r.ConfigInfo()
	if info.Source != "" {
		t.Errorf("Source = %q, want empty", info.Source)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Skipf("hostname: %v", err)
	}
	if info.Name != host {
		t.Errorf("Name = %q, want hostname %q", info.Name, host)
	}
	if info.TcpPort != DefaultTcpPort {
		t.Errorf("TcpPort = %d, want default %d", info.TcpPort, DefaultTcpPort)
	}
	if info.UdpPort != 0 || info.TlsMode != "" || info.SecureOnly {
		t.Errorf("unexpected snapshot: %+v", info)
	}
	if len(info.Routes) != 0 {
		t.Errorf("len(Routes) = %d, want 0", len(info.Routes))
	}
}

// TestConfigInfoWithNetIdRouter: routers built without a
// config file carry the zero-value snapshot.
func TestConfigInfoWithNetIdRouter(t *testing.T) {
	r := NewRouterWithNetId(ads.NetId{1, 2, 3, 4}, "127.0.0.1:0")
	got := r.ConfigInfo()
	if got.Source != "" || got.Name != "" || got.TcpPort != 0 ||
		got.TlsMode != "" || got.SecureOnly || len(got.Routes) != 0 {
		t.Errorf("ConfigInfo = %+v, want zero value", got)
	}
}
