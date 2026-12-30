package main

import (
	"fmt"
	"io"
	"log/slog"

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
	case info.TlsMode != "":
		return "inbound " + info.TlsMode
	default:
		return "off (unsecure ADS allowed)"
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
	if rt.Name == "" {
		return fmt.Sprintf("%s via %s%s", rt.NetId, rt.Address, sec)
	}
	return fmt.Sprintf("%s: %s via %s%s", rt.Name, rt.NetId, rt.Address, sec)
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
	return slog.LevelInfo
}
