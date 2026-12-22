package router

import (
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

// TestParseConfigValid checks the documented config shape parses and
// validates.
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

// TestParseConfigDefaults checks TcpPort defaults to 48898 when omitted.
func TestParseConfigDefaults(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{"AmsRouter": {"NetId": "1.2.3.4.5.6"}}`))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.AmsRouter.TcpPort != 48898 {
		t.Fatalf("TcpPort = %d, want default 48898", cfg.AmsRouter.TcpPort)
	}
}

// TestParseConfigInvalid checks every validation rule from R7.
func TestParseConfigInvalid(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string // substring of the expected error
	}{
		{"missing NetId", `{"AmsRouter": {}}`, "NetId is required"},
		{"malformed NetId", `{"AmsRouter": {"NetId": "1.2.3"}}`, "invalid net id"},
		{"bad segment", `{"AmsRouter": {"NetId": "1.2.3.4.5.256.1"}}`, "invalid net id"},
		{"bad type", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "RemoteConnections": [{"Name":"x","Address":"h","NetId":"1.2.3.4.5.7","Type":"UDP"}]}}`, "unsupported Type"},
		{"missing address", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "RemoteConnections": [{"Name":"x","NetId":"1.2.3.4.5.7","Type":"TCP_IP"}]}}`, "Address is required"},
		{"duplicate netid", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "RemoteConnections": [{"Name":"x","Address":"a","NetId":"1.2.3.4.5.7","Type":"TCP_IP"},{"Name":"y","Address":"b","NetId":"1.2.3.4.5.7","Type":"TCP_IP"}]}}`, "duplicate NetId"},
		{"port out of range", `{"AmsRouter": {"NetId": "1.2.3.4.5.6", "TcpPort": 70000}}`, "out of range"},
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

// TestLoadRoutes checks that configured remote connections populate the
// route table with normalized gateways. Dial failures are tolerated (the
// dispatcher re-dials on first use), so the addresses point at a closed
// local port.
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

// TestNormalizeGateway checks the default-port append behaviour, including
// bare and bracketed IPv6 literals: the old strings.Contains(":") check
// misclassified "fe80::1" as already carrying a port.
func TestNormalizeGateway(t *testing.T) {
	tests := []struct{ in, want string }{
		{"host", "host:48898"},
		{"host:1234", "host:1234"},
		{"192.168.1.5", "192.168.1.5:48898"},
		{"192.168.1.5:1234", "192.168.1.5:1234"},
		{"fe80::1", "[fe80::1]:48898"},
		{"[fe80::1]", "[fe80::1]:48898"},
		{"[fe80::1]:48898", "[fe80::1]:48898"},
		{"[2001:db8::1]", "[2001:db8::1]:48898"},
	}
	for _, tc := range tests {
		if got := normalizeGateway(tc.in); got != tc.want {
			t.Errorf("normalizeGateway(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
