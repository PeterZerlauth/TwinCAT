package main

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/PeterZerlauth/TwinCAT/logging"
	"github.com/PeterZerlauth/TwinCAT/router"
)

// printConfigInfo writes the startup config summary to
// w: source file, identity, TLS, logging, routes.
func printConfigInfo(w io.Writer, info router.ConfigInfo, netId string, level slog.Level) {
	_, _ = fmt.Fprintf(w, "ads-router: config %s\n", configSourceLabel(info.Source))
	_, _ = fmt.Fprintf(w, "  name:   %s\n", info.Name)
	_, _ = fmt.Fprintf(w, "  netid:  %s\n", netId)
	_, _ = fmt.Fprintf(w, "  tls:    %s\n", tlsLabel(info))
	_, _ = fmt.Fprintf(w, "  log:    %s to %s\n", logging.LevelName(level), logDestLabel(info.LogFile))
	printDisabledListeners(w, info)
	printRoutes(w, info.Routes)
}

// configSourceLabel names the config source, flagging
// the zero-config fallback.
func configSourceLabel(source string) string {
	if source == "" {
		return "zero-config (no config file; host defaults)"
	}
	return source
}

// tlsLabel describes the inbound TLS posture.
func tlsLabel(info router.ConfigInfo) string {
	switch {
	case info.SecureOnly:
		return "secure-only (inbound " + info.TlsMode + ")"
	case info.DisableTls:
		return "disabled (DisableAdsTlsListening)"
	case info.TlsMode != "":
		return "inbound " + info.TlsMode
	default:
		return "off (unsecure ADS allowed)"
	}
}

// printDisabledListeners notes listener toggles; it
// prints nothing when all listeners are enabled.
func printDisabledListeners(w io.Writer, info router.ConfigInfo) {
	var off []string
	if info.DisableTcp && !info.SecureOnly {
		off = append(off, "tcp")
	}
	if info.DisableTls {
		off = append(off, "tls")
	}
	if info.DisableUdp {
		off = append(off, "udp")
	}
	if len(off) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "  listen: disabled %s\n", strings.Join(off, ", "))
}

// printListenStatus writes the post-start status lines,
// honoring the listener-disable toggles.
func printListenStatus(w io.Writer, info router.ConfigInfo, listenAddr, udpAddr string) {
	switch {
	case info.SecureOnly:
		_, _ = fmt.Fprintln(w, "ADS Router: secure-only mode (unsecure ADS disabled)")
	case info.DisableTcp:
		_, _ = fmt.Fprintln(w, "ADS Router: plain TCP listener disabled (DisableAdsTcpListening)")
	default:
		_, _ = fmt.Fprintf(w, "ADS Router listening on %s\n", listenAddr)
	}
	if udpAddr != "" && !info.DisableUdp {
		_, _ = fmt.Fprintf(w, "ADS UDP discovery/addroute on %s\n", udpAddr)
	}
}

// logDestLabel names where log records go.
func logDestLabel(file string) string {
	if file == "" {
		return "stderr"
	}
	return file
}

// printRoutes writes the configured route table.
func printRoutes(w io.Writer, routes []router.RouteInfo) {
	if len(routes) == 0 {
		_, _ = fmt.Fprintln(w, "  routes: none")
		return
	}
	_, _ = fmt.Fprintf(w, "  routes: %d\n", len(routes))
	for _, rt := range routes {
		_, _ = fmt.Fprintf(w, "    %s\n", routeLine(rt))
	}
}

// routeLine formats one route: label, NetId, gateway.
func routeLine(rt router.RouteInfo) string {
	sec := ""
	if rt.Tls {
		sec = " (TLS)"
	}
	dir := ""
	if rt.Unidirectional {
		dir = " send-only"
	}
	if rt.Name == "" {
		return fmt.Sprintf("%s via %s%s%s", rt.NetId, rt.Address, sec, dir)
	}
	return fmt.Sprintf("%s: %s via %s%s%s", rt.Name, rt.NetId, rt.Address, sec, dir)
}

// effectiveLevel resolves the log level in effect:
// -log wins over the config's Logging.Level.
func effectiveLevel(flagLevel int, flagSet bool, cfgLevel string) slog.Level {
	if flagSet {
		return slog.Level(flagLevel)
	}
	if cfgLevel != "" {
		if l, ok := logging.ParseLevel(cfgLevel); ok {
			return l
		}
	}
	return slog.LevelError
}
