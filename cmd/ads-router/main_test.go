package main

import (
	"os"
	"os/exec"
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

// TestPrintUsageCoversCommands: the slim help covers every
// command and flag, and points at -show for the schema; it
// must not embed the config schema itself.
func TestPrintUsageCoversCommands(t *testing.T) {
	var b strings.Builder
	printUsage(&b)
	s := b.String()
	for _, want := range []string{
		"-config", "-log", "-show", "/h",
		"-install", "-uninstall", "-status", "-service",
		"48898", "48899", "30000", "30127",
		"AmsRouter__", "tlsv1.3",
		"Examples", "config.json", "ads-router -show",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("usage text missing %q", want)
		}
	}
	for _, not := range []string{
		"AllowedUsers", "Fingerprint", "TCP_IP", "8016",
		"SelfSigned", "SharedCA", "CertFile", "KeyFile",
		"PfxFile", "CaFile", "IgnoreCn", "Hostname",
		"Unidirectional",
	} {
		if strings.Contains(s, not) {
			t.Errorf("usage text should not embed schema key %q", not)
		}
	}
}

// TestPrintConfigSchema: the schema text documents every
// config key of router.Config.
func TestPrintConfigSchema(t *testing.T) {
	var b strings.Builder
	printConfigSchema(&b)
	s := b.String()
	for _, want := range []string{
		"Configuration file (JSON):",
		"AmsRouter", "Name", "NetId", "TcpPort", "TlsPort", "UdpPort",
		"AllowUnsecureAds", "Logging", "Level", "File",
		"Tls", "Mode", "SelfSigned", "SharedCA", "Fingerprint",
		"CertFile", "KeyFile", "PfxFile", "PfxPassword", "CaFile",
		"IgnoreCn", "Hostname",
		"AllowedUsers", "Username", "Password",
		"RemoteConnections", "Address", "Type", "TCP_IP",
		"DisableAdsTcpListening", "DisableAdsTlsListening",
		"DisableAdsDiscovery", "Unidirectional",
		"48898", "48899", "8016",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("config schema missing %q", want)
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

// TestMissingConfigFails: an explicitly named config file
// that does not exist fails before the router binds.
func TestMissingConfigFails(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not available")
	}
	missing := filepath.Join(t.TempDir(), "nope.json")
	cmd := exec.Command(goTool, "run", ".", "-config", missing)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("router with missing config exited 0; output:\n%s", out)
	}
	if !strings.Contains(string(out), "router:") {
		t.Fatalf("output lacks the router error prefix:\n%s", out)
	}
}

// TestEnableUDPDefault: unset UDP config gets the
// 48899 default; an explicit config value is kept.
func TestEnableUDPDefault(t *testing.T) {
	r := router.NewRouterWithNetId(ads.NetId{1, 2, 3, 4}, "127.0.0.1:0")
	enableUDPDefault(r)
	if got := r.UDPListenAddress(); got != ":48899" {
		t.Fatalf("UDPListenAddress = %q, want :48899", got)
	}
	r2 := router.NewRouterWithNetId(ads.NetId{1, 2, 3, 5}, "127.0.0.1:0")
	r2.EnableUDP(":14889")
	enableUDPDefault(r2)
	if got := r2.UDPListenAddress(); got != ":14889" {
		t.Fatalf("UDPListenAddress = %q, want :14889", got)
	}
}

// TestNewRouterRejectsBadConfig: malformed JSON and schema
// violations are rejected when the config loads.
func TestNewRouterRejectsBadConfig(t *testing.T) {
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
		if _, err := router.NewRouter(p); err == nil {
			t.Errorf("NewRouter(%s) = nil error, want error", name)
		}
	}
}
