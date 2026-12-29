// adstool: Go port of the C++ AdsTool CLI.
package main

// gateway.go — port of ParseGateway / ReadCredentials (main.cpp).

import (
	"bufio"
	"os"
	"strings"
)

// parseGateway ports ParseGateway: validates the --gw/--tls-*
// combination, reads --tls-credentials, builds the gateway config.
// The Go client has no Secure ADS yet: --tls-gw is a runtime error.
func parseGateway(global *parameterList) gatewayConfig {
	plain := global.getString("--gw")
	secure := global.getString("--tls-gw")
	caFile := global.getString("--tls-ca")
	certFile := global.getString("--tls-cert")
	fingerprint := global.getString("--tls-fingerprint")
	credentials := global.getString("--tls-credentials")

	if plain != "" && secure != "" {
		usage("Use either --gw or --tls-gw\n")
	}
	// never fall back to plain ADS if Secure ADS was asked for
	if secure == "" && (caFile != "" || certFile != "" ||
		fingerprint != "" || credentials != "") {
		usage("--tls-* options need --tls-gw\n")
	}
	// a shared CA identifies the target and authorizes us
	if caFile != "" && (fingerprint != "" || credentials != "") {
		usage("--tls-ca doesn't take --tls-fingerprint or " +
			"--tls-credentials\n")
	}
	if credentials != "" {
		readCredentials(credentials)
	}
	if secure != "" {
		panic(exErr("Secure ADS gateway (--tls-gw) is not supported " +
			"by the Go client yet"))
	}
	return gatewayConfig{
		gateway:     plain,
		connectTmms: uint32(global.getUint("--connect-timeout", 20000, 32)),
	}
}

// readCredentials ports ReadCredentials: a "key=value" file with
// username/password. Unknown keys or a missing '=' are runtime
// errors. WarnIfAccessibleByOthers has no portable equivalent.
func readCredentials(path string) {
	f, err := os.Open(path)
	if err != nil {
		panic(exErr("opening '" + path + "' failed"))
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text() // ScanLines strips a trailing '\r'
		if line == "" || line[0] == '#' {
			continue
		}
		equals := strings.Index(line, "=")
		if equals < 0 {
			panic(exErr("'" + path + "' contains a line without '='"))
		}
		switch line[:equals] {
		case "password", "username":
			// values feed the (unsupported) Secure ADS path only
		default:
			panic(exErr("'" + path + "' contains unknown key '" +
				line[:equals] + "'"))
		}
	}
}
