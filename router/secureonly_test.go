package router

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// freePort reserves a port with a probe listener and
// releases it for the router under test to bind.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal("probe listener is not TCP")
	}
	port := addr.Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// TestRouterSecureOnly: AllowUnsecureAds=false binds only
// the Secure ADS port; plain AMS connections are refused.
func TestRouterSecureOnly(t *testing.T) {
	tcpPort := freePort(t)
	tlsPort := freePort(t)
	pfx, err := filepath.Abs(filepath.Join("testdata", "test.p12"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"AmsRouter":{`+
		`"AllowUnsecureAds":false,`+
		`"TcpPort":%d,"TlsPort":%d,`+
		`"Tls":{"Mode":"SelfSigned","Fingerprint":"%s",`+
		`"PfxFile":%q,"PfxPassword":"testpw"}}}`,
		tcpPort, tlsPort, strings.Repeat("ab", 32), pfx)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := NewRouter(path)
	if err != nil {
		t.Fatal(err)
	}
	if !r.SecureOnly() {
		t.Fatal("SecureOnly() = false, want true")
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}

	// The Secure ADS port accepts TCP connections.
	tlsConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tlsPort))
	if err != nil {
		t.Errorf("TLS port refused: %v", err)
	} else {
		_ = tlsConn.Close()
	}
	// Plain AMS must be refused.
	plainConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tcpPort))
	if err == nil {
		_ = plainConn.Close()
		t.Error("plain AMS port accepted in secure-only mode")
	}

	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	r.Wait()
}
