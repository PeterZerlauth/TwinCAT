package router

import (
	"strconv"
	"strings"
	"testing"
	"time"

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
	if got := cfg.ListenAddr(); got != ":48898" {
		t.Fatalf("ListenAddr = %q, want :48898", got)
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
		{"negative dial timeout", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "RemoteConnections": [{"Name":"x","Address":"a","NetId":"1.2.3.4.5.7","Type":"TCP_IP","DialTimeoutMs":-1}]}}`, "DialTimeoutMs"},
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

// TestLoadRoutesDialTimeout: DialTimeoutMs bounds the
// route dial; unset keeps the package default.
func TestLoadRoutesDialTimeout(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{
      "AmsRouter": {
        "NetId": "192.168.1.20.1.1",
        "RemoteConnections": [
          { "Name": "r1", "Address": "127.0.0.1:1", "NetId": "192.168.1.21.1.1", "Type": "TCP_IP", "DialTimeoutMs": 250 },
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
	rt := r.routes[ads.NetId{192, 168, 1, 21, 1, 1}]
	if rt == nil || rt.dialTimeout != 250*time.Millisecond {
		t.Fatalf("r1 dialTimeout = %+v, want 250ms", rt)
	}
	rt = r.routes[ads.NetId{192, 168, 1, 22, 1, 1}]
	if rt == nil || rt.dialTimeout != dialTimeout {
		t.Fatalf("r2 dialTimeout = %+v, want default %v", rt, dialTimeout)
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

// TestTlsListenAddr formats the TLS listen address.
func TestTlsListenAddr(t *testing.T) {
	cfg := &RouterConfig{}
	cfg.AmsRouter.TlsPort = 8016
	if got := cfg.TlsListenAddr(); got != ":8016" {
		t.Fatalf("TlsListenAddr = %q, want :8016", got)
	}
}
