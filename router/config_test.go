package router

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

const validConfig = `{
  "AmsRouter": {
    "Name": "MyLocalSystem",
    "NetId": "192.168.1.20.1.1",
    "TcpPort": 48898,
    "RemoteConnections": [
      { "Name": "RemoteSystem1", "Address": "RemoteSystem1", "NetId": "192.168.1.21.1.1", "Type": "TCP_IP" },
      { "Name": "RemoteSystem2", "Address": "192.168.1.22",  "NetId": "192.168.1.22.1.1", "Type": "TCP_IP" }
    ]
  }
}`

// TestParseConfigValid: the documented config parses.
func TestParseConfigValid(t *testing.T) {
	cfg, err := ParseConfig([]byte(validConfig))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	netId, err := cfg.NetId()
	if err != nil || netId != testNetId {
		t.Fatalf("NetId = %v, %v; want %s", netId, err, testNetId)
	}
	if cfg.AmsRouter.TcpPort != 48898 {
		t.Fatalf("TcpPort = %d, want 48898", cfg.AmsRouter.TcpPort)
	}
	if got := cfg.ListenAddress(); got != ":48898" {
		t.Fatalf("ListenAddress = %q, want :48898", got)
	}
	if len(cfg.AmsRouter.RemoteConnections) != 2 {
		t.Fatalf("RemoteConnections = %d, want 2", len(cfg.AmsRouter.RemoteConnections))
	}
}

// TestParseConfigDefaults: TcpPort defaults to 48898.
func TestParseConfigDefaults(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{"AmsRouter": {"NetId": "1.2.3.4.5.6"}}`))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.AmsRouter.TcpPort != 48898 {
		t.Fatalf("TcpPort = %d, want default 48898", cfg.AmsRouter.TcpPort)
	}
}

// TestParseConfigInvalid: every R7 validation rule.
func TestParseConfigInvalid(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string // substring of the expected error
	}{
		{"malformed NetId", `{"AmsRouter": {"NetId": "1.2.3"}}`, "invalid net id"},
		{"bad segment", `{"AmsRouter": {"NetId": "1.2.3.4.5.256.1"}}`, "invalid net id"},
		{"bad type", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "RemoteConnections": [{"Name":"x","Address":"h","NetId":"1.2.3.4.5.7","Type":"UDP"}]}}`, "unsupported Type"},
		{"missing address", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "RemoteConnections": [{"Name":"x","NetId":"1.2.3.4.5.7","Type":"TCP_IP"}]}}`, "Address is required"},
		{"duplicate netid", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "RemoteConnections": [{"Name":"x","Address":"a","NetId":"1.2.3.4.5.7","Type":"TCP_IP"},{"Name":"y","Address":"b","NetId":"1.2.3.4.5.7","Type":"TCP_IP"}]}}`, "duplicate NetId"},
		{"port out of range", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "TcpPort": 70000}}`, "out of range"},
		{"udp port out of range", `{"AmsRouter": {"UdpPort": 70000}}`, "out of range"},
		{"broken json", `{`, "bad config"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseConfig([]byte(tc.json))
			if err == nil {
				t.Fatalf("ParseConfig(%s): want error", tc.json)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseConfig error = %q, want containing %q", err, tc.want)
			}
		})
	}
}

// TestLoadRoutes: config connections become routes.
// Dial failure is tolerated; re-dial on first use.
func TestLoadRoutes(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{
      "AmsRouter": {
        "NetId": "192.168.1.20.1.1",
        "RemoteConnections": [
          { "Name": "r1", "Address": "127.0.0.1:1", "NetId": "192.168.1.21.1.1", "Type": "TCP_IP" },
          { "Name": "r2", "Address": "127.0.0.1:2", "NetId": "192.168.1.22.1.1", "Type": "TCP_IP" }
        ]
      }
    }`))
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter()
	cfg.LoadRoutes(r)

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.routes) != 2 {
		t.Fatalf("routes = %d, want 2", len(r.routes))
	}
	rt, ok := r.routes[ads.NetId{192, 168, 1, 21, 1, 1}]
	if !ok {
		t.Fatal("route for r1 missing")
	}
	if rt.gateway != "127.0.0.1:1" || rt.refs != 1 {
		t.Fatalf("route r1 = %+v", rt)
	}
}

// TestNormalizeGateway: default port, bare and IPv6.
func TestNormalizeGateway(t *testing.T) {
	tests := []struct {
		in, port string
		want     string
	}{
		{"host", "48898", "host:48898"},
		{"host:1234", "48898", "host:1234"},
		{"192.168.1.5", "48898", "192.168.1.5:48898"},
		{"192.168.1.5:1234", "48898", "192.168.1.5:1234"},
		{"fe80::1", "48898", "[fe80::1]:48898"},
		{"[fe80::1]", "48898", "[fe80::1]:48898"},
		{"[fe80::1]:48898", "48898", "[fe80::1]:48898"},
		{"[2001:db8::1]", "48898", "[2001:db8::1]:48898"},
		{"host", "8016", "host:8016"},
		{"192.168.0.8", "8016", "192.168.0.8:8016"},
		{"[2001:db8::1]", "8016", "[2001:db8::1]:8016"},
	}
	for _, tc := range tests {
		port, err := strconv.Atoi(tc.port)
		if err != nil {
			t.Fatal(err)
		}
		if got := normalizeGateway(tc.in, port); got != tc.want {
			t.Errorf("normalizeGateway(%q, %s) = %q, want %q", tc.in, tc.port, got, tc.want)
		}
	}
}

// TestAddRouteWithTLSPort: secure routes default to :8016
// when the address carries no port (AdsLib rule).
func TestAddRouteWithTLSPort(t *testing.T) {
	r := newTestRouter()
	netId := ads.NetId{10, 0, 0, 1, 1, 1}
	// Dial fails fast (invalid SSC config, no listener);
	// the route stays registered with the TLS port.
	_ = r.AddRouteWithTLS(netId, "10.0.0.9", &TlsConfig{Mode: "SelfSigned"})

	r.mu.Lock()
	defer r.mu.Unlock()
	rt, ok := r.routes[netId]
	if !ok {
		t.Fatal("route missing after AddRouteWithTLS")
	}
	if rt.gateway != "10.0.0.9:8016" {
		t.Fatalf("gateway = %q, want 10.0.0.9:8016", rt.gateway)
	}
	if rt.tls == nil {
		t.Fatal("route tls config not stored")
	}
}

// TestTlsListenAddress formats the TLS listen address.
func TestTlsListenAddress(t *testing.T) {
	cfg := &RouterConfig{}
	cfg.AmsRouter.TlsPort = 8016
	if got := cfg.TlsListenAddress(); got != ":8016" {
		t.Fatalf("TlsListenAddress = %q, want :8016", got)
	}
}

// TestNewRouterUdpPort: config UdpPort wires the UDP
// listen address; unset stays empty (library opt-in,
// cmd/ads-router supplies the 48899 default).
func TestNewRouterUdpPort(t *testing.T) {
	write := func(content string) string {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	r, err := NewRouter(write(`{"AmsRouter":{"UdpPort":48999}}`))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if got := r.UDPListenAddress(); got != ":48999" {
		t.Fatalf("UDPListenAddress = %q, want :48999", got)
	}
	r2, err := NewRouter(write(`{"AmsRouter":{}}`))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if got := r2.UDPListenAddress(); got != "" {
		t.Fatalf("UDPListenAddress = %q, want empty", got)
	}
}

// TestParseConfigLogging: the Logging block round-trips;
// an unknown level name is rejected at parse time.
func TestParseConfigLogging(t *testing.T) {
	cfg, err := ParseConfig([]byte(
		`{"AmsRouter":{"Logging":{"Level":"debug","File":"/var/log/ads/x.log"}}}`))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.AmsRouter.Logging.Level != "debug" {
		t.Errorf("Level = %q", cfg.AmsRouter.Logging.Level)
	}
	if cfg.AmsRouter.Logging.File != "/var/log/ads/x.log" {
		t.Errorf("File = %q", cfg.AmsRouter.Logging.File)
	}
	if _, err := ParseConfig([]byte(`{"AmsRouter":{"Logging":{"Level":"verbose"}}}`)); err == nil {
		t.Fatal("invalid Logging.Level accepted")
	}
}

// TestParseConfigEnvOverrides: AmsRouter__* env vars win
// over the file; bad values are rejected.
func TestParseConfigEnvOverrides(t *testing.T) {
	t.Setenv("AmsRouter__Name", "EnvSystem")
	t.Setenv("AmsRouter__NetId", "192.168.9.9.1.1")
	t.Setenv("AmsRouter__TcpPort", "49000")
	t.Setenv("AmsRouter__AllowUnsecureAds", "true")
	t.Setenv("AmsRouter__Logging__Level", "debug")
	t.Setenv("AmsRouter__Logging__File", "/tmp/env.log")

	cfg, err := ParseConfig([]byte(
		`{"AmsRouter":{"Name":"FileSystem","NetId":"192.168.1.20.1.1","TcpPort":48898}}`))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.AmsRouter.Name != "EnvSystem" {
		t.Errorf("Name = %q, want EnvSystem", cfg.AmsRouter.Name)
	}
	if cfg.AmsRouter.NetId != "192.168.9.9.1.1" {
		t.Errorf("NetId = %q", cfg.AmsRouter.NetId)
	}
	if cfg.AmsRouter.TcpPort != 49000 {
		t.Errorf("TcpPort = %d, want 49000", cfg.AmsRouter.TcpPort)
	}
	if cfg.AmsRouter.AllowUnsecureAds == nil || !*cfg.AmsRouter.AllowUnsecureAds {
		t.Errorf("AllowUnsecureAds = %v, want true", cfg.AmsRouter.AllowUnsecureAds)
	}
	if cfg.AmsRouter.Logging.Level != "debug" || cfg.AmsRouter.Logging.File != "/tmp/env.log" {
		t.Errorf("Logging = %+v", cfg.AmsRouter.Logging)
	}

	t.Setenv("AmsRouter__TcpPort", "not-a-port")
	if _, err := ParseConfig([]byte(`{"AmsRouter":{}}`)); err == nil {
		t.Fatal("bad AmsRouter__TcpPort accepted")
	}
	t.Setenv("AmsRouter__AllowUnsecureAds", "maybe")
	if _, err := ParseConfig([]byte(`{"AmsRouter":{}}`)); err == nil {
		t.Fatal("bad AmsRouter__AllowUnsecureAds accepted")
	}
}

// TestParseConfigAllowUnsecureAds: false requires TLS on
// the router itself and on every route; the default (absent
// key) keeps plain AMS allowed.
func TestParseConfigAllowUnsecureAds(t *testing.T) {
	plain := `{"AmsRouter":{"TcpPort":48898}}`
	if _, err := ParseConfig([]byte(plain)); err != nil {
		t.Fatalf("default (allow) rejected: %v", err)
	}

	noTLS := `{"AmsRouter":{"AllowUnsecureAds":false}}`
	if _, err := ParseConfig([]byte(noTLS)); err == nil {
		t.Error("AllowUnsecureAds=false without Tls accepted")
	}

	routeNoTLS := `{"AmsRouter":{"AllowUnsecureAds":false,"Tls":{"Mode":"SelfSigned","Fingerprint":"` +
		strings.Repeat("ab", 32) + `"},` +
		`"RemoteConnections":[{"Name":"r","Address":"h","NetId":"192.168.1.21.1.1","Type":"TCP_IP"}]}}`
	if _, err := ParseConfig([]byte(routeNoTLS)); err == nil {
		t.Error("route without Tls accepted under AllowUnsecureAds=false")
	}

	ok := `{"AmsRouter":{"AllowUnsecureAds":false,"Tls":{"Mode":"SelfSigned","Fingerprint":"` +
		strings.Repeat("ab", 32) + `"},` +
		`"RemoteConnections":[{"Name":"r","Address":"h","NetId":"192.168.1.21.1.1","Type":"TCP_IP",` +
		`"Tls":{"Mode":"SelfSigned","Fingerprint":"` + strings.Repeat("cd", 32) + `"}}]}}`
	cfg, err := ParseConfig([]byte(ok))
	if err != nil {
		t.Fatalf("secure-only config rejected: %v", err)
	}
	if cfg.allowUnsecure() {
		t.Error("allowUnsecure() = true, want false")
	}
}
