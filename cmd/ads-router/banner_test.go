package main

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/router"
)

// TestPrintConfigInfoFull checks the banner for a fully
// configured router: file, identity, TLS, log, routes.
func TestPrintConfigInfoFull(t *testing.T) {
	info := router.ConfigInfo{
		Source:   "/etc/ads-router/config.json",
		Name:     "TestRouter",
		TcpPort:  48898,
		UdpPort:  48899,
		TlsPort:  8016,
		TlsMode:  "SelfSigned",
		LogLevel: "Debug",
		LogFile:  "/var/log/ads-router.log",
		Routes: []router.RouteInfo{
			{Name: "plc", NetId: "192.168.56.1.1.1", Address: "192.168.56.1"},
			{Name: "", NetId: "10.0.0.5.1.1", Address: "10.0.0.5", Tls: true},
		},
	}
	var b strings.Builder
	printConfigInfo(&b, info, "192.168.1.20.1.1", slog.LevelDebug)
	want := "ads-router: config /etc/ads-router/config.json\n" +
		"  name:   TestRouter\n" +
		"  netid:  192.168.1.20.1.1\n" +
		"  tls:    inbound SelfSigned\n" +
		"  log:    Debug to /var/log/ads-router.log\n" +
		"  routes: 2\n" +
		"    plc: 192.168.56.1.1.1 via 192.168.56.1\n" +
		"    10.0.0.5.1.1 via 10.0.0.5 (TLS)\n"
	if got := b.String(); got != want {
		t.Errorf("printConfigInfo =\n%s\nwant\n%s", got, want)
	}
}

// TestPrintConfigInfoZeroConfig checks the banner for the
// zero-config fallback: no file, no routes, secure-only.
func TestPrintConfigInfoZeroConfig(t *testing.T) {
	info := router.ConfigInfo{
		Name:       "buildhost",
		TlsMode:    "SelfSigned",
		SecureOnly: true,
	}
	var b strings.Builder
	printConfigInfo(&b, info, "10.0.0.2.1.1", slog.LevelError)
	want := "ads-router: config zero-config (no config file; host defaults)\n" +
		"  name:   buildhost\n" +
		"  netid:  10.0.0.2.1.1\n" +
		"  tls:    secure-only (inbound SelfSigned)\n" +
		"  log:    Error to stderr\n" +
		"  routes: none\n"
	if got := b.String(); got != want {
		t.Errorf("printConfigInfo =\n%s\nwant\n%s", got, want)
	}
}

// TestEffectiveLevel: -log wins over the config level;
// unknown or empty config levels fall back to Error.
func TestEffectiveLevel(t *testing.T) {
	cases := []struct {
		name     string
		flag     int
		flagSet  bool
		cfgLevel string
		want     slog.Level
	}{
		{"flag wins", int(slog.LevelWarn), true, "Debug", slog.LevelWarn},
		{"config level", 0, false, "Warning", slog.LevelWarn},
		{"empty config", 0, false, "", slog.LevelError},
		{"unknown config", 0, false, "bogus", slog.LevelError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := effectiveLevel(c.flag, c.flagSet, c.cfgLevel); got != c.want {
				t.Errorf("effectiveLevel = %v, want %v", got, c.want)
			}
		})
	}
}

// TestPrintConfigInfoDisabledListeners: listener toggles
// show on a listen line; send-only routes are marked.
func TestPrintConfigInfoDisabledListeners(t *testing.T) {
	info := router.ConfigInfo{
		Name:       "TestRouter",
		DisableTcp: true,
		DisableUdp: true,
		Routes: []router.RouteInfo{
			{Name: "plc", NetId: "192.168.56.1.1.1", Address: "192.168.0.8", Unidirectional: true},
		},
	}
	var b strings.Builder
	printConfigInfo(&b, info, "192.168.1.20.1.1", slog.LevelError)
	want := "ads-router: config zero-config (no config file; host defaults)\n" +
		"  name:   TestRouter\n" +
		"  netid:  192.168.1.20.1.1\n" +
		"  tls:    off (unsecure ADS allowed)\n" +
		"  log:    Error to stderr\n" +
		"  listen: disabled tcp, udp\n" +
		"  routes: 1\n" +
		"    plc: 192.168.56.1.1.1 via 192.168.0.8 send-only\n"
	if got := b.String(); got != want {
		t.Errorf("printConfigInfo =\n%s\nwant\n%s", got, want)
	}
}

// TestTlsLabelDisabled: the DisableTls toggle shows on
// the tls line.
func TestTlsLabelDisabled(t *testing.T) {
	info := router.ConfigInfo{DisableTls: true, TlsMode: "SelfSigned"}
	if got := tlsLabel(info); got != "disabled (DisableAdsTlsListening)" {
		t.Errorf("tlsLabel = %q, want the disabled label", got)
	}
}

// TestPrintListenStatus: the status lines honor the
// listener toggles; secure-only wins over DisableTcp.
func TestPrintListenStatus(t *testing.T) {
	cases := []struct {
		name       string
		info       router.ConfigInfo
		listenAddr string
		udpAddr    string
		want       string
	}{
		{
			name:       "plain",
			info:       router.ConfigInfo{},
			listenAddr: "0.0.0.0:48898",
			udpAddr:    ":48899",
			want: "ADS Router listening on 0.0.0.0:48898\n" +
				"ADS UDP discovery/addroute on :48899\n",
		},
		{
			name:       "secure only",
			info:       router.ConfigInfo{SecureOnly: true},
			listenAddr: "0.0.0.0:48898",
			udpAddr:    ":48899",
			want: "ADS Router: secure-only mode (unsecure ADS disabled)\n" +
				"ADS UDP discovery/addroute on :48899\n",
		},
		{
			name:       "tcp disabled",
			info:       router.ConfigInfo{DisableTcp: true},
			listenAddr: "0.0.0.0:48898",
			udpAddr:    ":48899",
			want: "ADS Router: plain TCP listener disabled (DisableAdsTcpListening)\n" +
				"ADS UDP discovery/addroute on :48899\n",
		},
		{
			name:       "udp disabled",
			info:       router.ConfigInfo{DisableUdp: true},
			listenAddr: "0.0.0.0:48898",
			udpAddr:    ":48899",
			want:       "ADS Router listening on 0.0.0.0:48898\n",
		},
		{
			name:       "secure only wins over tcp disabled",
			info:       router.ConfigInfo{SecureOnly: true, DisableTcp: true},
			listenAddr: "0.0.0.0:48898",
			want:       "ADS Router: secure-only mode (unsecure ADS disabled)\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b strings.Builder
			printListenStatus(&b, c.info, c.listenAddr, c.udpAddr)
			if got := b.String(); got != c.want {
				t.Errorf("printListenStatus =\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}
