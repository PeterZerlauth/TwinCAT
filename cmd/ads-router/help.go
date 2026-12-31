package main

import (
	"fmt"
	"io"
)

// helpTokens are the argv tokens that request help.
var helpTokens = []string{"-h", "-help", "/h", "/help", "help"}

// wantHelp reports whether args holds a help token.
// Both dash and slash spellings count (Windows console
// tools accept /-prefixed flags).
func wantHelp(args []string) bool {
	for _, a := range args {
		for _, h := range helpTokens {
			if a == h {
				return true
			}
		}
	}
	return false
}

// printUsage writes the full console help to w.
func printUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, usageText)
}

// usageText is the complete console help: CLI flags, the
// full config schema, notes and examples.
const usageText = `ads-router — Go AMS router (TwinCAT ADS protocol)

Usage:
  ads-router [-config <file>] [-log <level>]
  ads-router -show [-config <file>]
  ads-router -h | -help | /h | /help | help
  ads-router -install | -uninstall | -start | -stop | -status

Flags:
  -config <file>    Router configuration JSON. Without -config the
                    router uses ./config.json when present, else the
                    per-user ~/.config/ads-router/config.json
                    (created with zero-config defaults when missing).
                    An explicitly named missing file is an error;
                    with no usable config location it runs
                    zero-config (port 48898, no routes).
  -log <level>      Protocol log level (slog.Level int; overrides
                    AmsRouter.Logging.Level when set)
  -show             Print the current configuration and exit: the
                    config file contents, or the annotated schema
                    when no config file exists.
  -h, -help, /h     Show this help and exit
  -install          Install as an OS service (Windows; admin shell).
                    Starts on boot, restarts on crash; a missing
                    config file is created next to the executable
                    on first start.
  -uninstall        Remove the installed OS service (Windows)
  -start            Start the installed OS service (Windows)
  -stop             Stop the installed OS service (Windows)
  -status           Show the installed OS service status (Windows)
  -service          Run under the OS service manager (internal)

Configuration:
  The router reads one JSON "AmsRouter" object. "ads-router -show"
  prints the current config file, or the fully annotated schema
  when no config file exists.

Notes:
  - Client connections get ports from the router-managed pool
    30000-30127 (fixed; not configurable).
  - Server devices register on the router and may use any AMS
    port outside that pool.
  - The UDP listener (default :48899) answers TwinCAT
    broadcast search and ADDROUTE requests; allow UDP 48899
    inbound in firewalls.
  - Route dial failures are not fatal: routes re-dial on use.
  - Logging defaults to Error (only app-stopping failures);
    Information adds operational records, Debug adds AMS
    frame traces. Logging.File writes slog records to a file
    (no rotation: use logrotate); empty logs to stderr.
  - Environment overrides: AmsRouter__Name, __NetId, __TcpPort,
    __TlsPort, __UdpPort, __AllowUnsecureAds, __DisableAdsTcpListening,
    __DisableAdsTlsListening, __DisableAdsDiscovery, __Logging__Level,
    __Logging__File (double underscore). RemoteConnections and
    Tls settings stay file-only.
  - Secure ADS needs TLS 1.3: Go's crypto/tls dropped the
    DHE-RSA suites TwinCAT uses for TLS 1.2. On the TwinCAT
    side set <Version>tlsv1.3</Version> under the route's Tls.
  - Stop with Ctrl-C or SIGTERM.
  - Windows service: logs go to the Windows Event Log; its
    config file defaults to config.json next to the executable
    and is created with zero-config defaults when missing.

Examples:
  ads-router                             # ./config.json, else ~/.config/ads-router/
  ads-router -show                       # print the current config
  ads-router -config /etc/ads/router.json -log -4   # debug frames
  ads-router -config tunnel.json         # routes to a remote PLC
  ads-router.exe -install                # Windows service (admin)
  ads-router.exe -start                  # start the service
`

// printConfigSchema writes the annotated configuration
// schema to w.
func printConfigSchema(w io.Writer) {
	_, _ = fmt.Fprint(w, configSchemaText)
}

// configSchemaText is the annotated JSON configuration
// schema; -show prints it when no config file exists.
const configSchemaText = `Configuration file (JSON):

  {
    "AmsRouter": {
      "Name": "LocalSystem",          // optional; defaults to hostname
      "NetId": "169.168.0.1.1.1",     // optional 6-dot AMS NetId; derived
                                      // from the host when omitted; never
                                      // use loopback 127.0.0.1.1.1
      "TcpPort": 48898,               // AMS/TCP listener (default 48898)
      "UdpPort": 48899,               // UDP discovery/ADDROUTE listener
                                      // (default 48899 when unset)
      "TlsPort": 8016,                // Secure ADS listener (default 8016);
                                      // bound only when "Tls" is set
      "AllowUnsecureAds": true,       // false: Secure ADS only; "Tls" is
                                      // required here and on every route
      "DisableAdsTcpListening": false, // true: skip the plain AMS/TCP
                                      // listener (Secure ADS/UDP only)
      "DisableAdsTlsListening": false, // true: skip the Secure ADS TLS
                                      // listener; conflicts with
                                      // AllowUnsecureAds=false
      "DisableAdsDiscovery": false,   // true: skip the UDP discovery/
                                      // ADDROUTE listener (overrides
                                      // the UdpPort default)
      "Logging": {                    // optional: logging config
        "Level": "Error",             // Trace|Debug|Information|Warning|
                                      // Error|Critical (case-insensitive)
        "File": ""                    // log file path; empty = stderr
      },
      "Tls": {                        // optional: inbound Secure ADS (TLS)
        "Mode": "SelfSigned",         // SelfSigned | SharedCA
        "Fingerprint": "9e:...",      // SelfSigned: peer cert SHA-256 (hex)
        "CertFile": "router.pem",     // PEM certificate
        "KeyFile": "router-key.pem",  // PEM private key
        "PfxFile": "",                // PKCS#12 (.pfx/.p12) identity with
        "PfxPassword": "",            // password; exclusive with PEM pair
        "CaFile": "ca.pem",           // SharedCA: CA bundle
        "IgnoreCn": false,            // skip hostname verification
        "Username": "",               // optional outbound credential
        "Password": "",               // optional outbound credential
        "Hostname": "",               // override sent TLS hostname
        "AllowedUsers": [             // credentials accepted inbound
          {"Username": "ads", "Password": "secret"}
        ]
      },
      "RemoteConnections": [          // optional: routes to remote AMS hosts
        {
          "Name": "plc",              // label
          "Address": "192.168.0.8",   // hostname or IPv4; dialled on demand
          "NetId": "192.168.56.1.1.1", // remote AMS NetId; must be unique
          "Type": "TCP_IP",           // the only supported type
          "Tls": { }                  // optional: Secure ADS for this route
                                      // (same shape as AmsRouter.Tls)
          "Unidirectional": false     // true: send-only route; inbound
                                      // ADS requests are refused
        }
      ]
    }
  }
`
