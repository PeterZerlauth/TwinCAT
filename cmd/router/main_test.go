package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
)

// TestWantHelp: every help spelling matches, in any
// position; near-misses do not.
func TestWantHelp(t *testing.T) {
	yes := [][]string{
		{"-h"}, {"-help"}, {"/h"}, {"/help"}, {"help"},
		{"-config", "x.json", "-h"}, {"/log", "/h"},
	}
	no := [][]string{
		{}, {"-config", "x.json"}, {"-log"}, {"helpme"},
		{"-h=true"}, {"/H"}, {"h"},
	}
	for _, args := range yes {
		if !wantHelp(args) {
			t.Errorf("wantHelp(%q) = false, want true", args)
		}
	}
	for _, args := range no {
		if wantHelp(args) {
			t.Errorf("wantHelp(%q) = true, want false", args)
		}
	}
}

// TestPrintUsageCoversSchema: the help text documents
// every flag and every config key of router.Config.
func TestPrintUsageCoversSchema(t *testing.T) {
	var b strings.Builder
	printUsage(&b)
	s := b.String()
	for _, want := range []string{
		"-config", "-log", "/h",
		"AmsRouter", "Name", "NetId", "TcpPort", "TlsPort", "UdpPort",
		"Tls", "Mode", "SelfSigned", "SharedCA", "Fingerprint",
		"CertFile", "KeyFile", "CaFile", "IgnoreCn", "Hostname",
		"AllowedUsers", "Username", "Password",
		"RemoteConnections", "Address", "Type", "TCP_IP",
		"48898", "48899", "8016", "30000", "30127",
		"Examples", "config.json",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("usage text missing %q", want)
		}
	}
}

// TestExplicitString: Set marks the flag as visited and
// stores the value; a fresh value defaults unvisited.
func TestExplicitString(t *testing.T) {
	e := &explicitString{val: "config.json"}
	if e.visited {
		t.Fatal("fresh explicitString reports visited")
	}
	if err := e.Set("tunnel.json"); err != nil {
		t.Fatal(err)
	}
	if !e.visited || e.val != "tunnel.json" || e.String() != "tunnel.json" {
		t.Fatalf("after Set: val=%q visited=%v", e.val, e.visited)
	}
}

// TestRunMissingConfig: an explicitly named config file
// that does not exist is an error before anything binds.
func TestRunMissingConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	if err := run(missing, 0, true); err == nil {
		t.Fatal("run(missing config, requireFile) = nil error, want error")
	}
}

// TestEnableUDPDefault: unset UDP config gets the
// 48899 default; an explicit config value is kept.
func TestEnableUDPDefault(t *testing.T) {
	r := router.NewRouterWithNetId(ads.NetId{1, 2, 3, 4}, "127.0.0.1:0")
	enableUDPDefault(r)
	if got := r.UDPListenAddr(); got != ":48899" {
		t.Fatalf("UDPListenAddr = %q, want :48899", got)
	}
	r2 := router.NewRouterWithNetId(ads.NetId{1, 2, 3, 5}, "127.0.0.1:0")
	r2.EnableUDP(":14889")
	enableUDPDefault(r2)
	if got := r2.UDPListenAddr(); got != ":14889" {
		t.Fatalf("UDPListenAddr = %q, want :14889", got)
	}
}

// TestRunInvalidConfig: malformed JSON and schema
// violations are rejected before anything binds.
func TestRunInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"bad.json":        `{not json`,
		"badport.json":    `{"AmsRouter":{"TcpPort":99999}}`,
		"badudpport.json": `{"AmsRouter":{"UdpPort":99999}}`,
		"badtype.json":    `{"AmsRouter":{"RemoteConnections":[{"Address":"h","NetId":"1.2.3.4.5.6","Type":"NOPE"}]}}`,
		"dupnetid.json": `{"AmsRouter":{"RemoteConnections":[
			{"Address":"a","NetId":"1.2.3.4.5.6","Type":"TCP_IP"},
			{"Address":"b","NetId":"1.2.3.4.5.6","Type":"TCP_IP"}]}}`,
	}
	for name, content := range cases {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := run(p, 0, true); err == nil {
			t.Errorf("run(%s) = nil error, want error", name)
		}
	}
}
