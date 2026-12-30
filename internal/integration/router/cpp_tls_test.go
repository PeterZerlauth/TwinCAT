//go:build cxx

// Secure ADS end-to-end tests driven by the original
// C++ AdsLib (cxx build tag): Beckhoff's own TlsSocket
// client against the Go router's TLS endpoint.

package integration

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/router"
)

// writeCppClientCert writes a self-signed ECDSA P-256
// client certificate: certificate and private key in one
// PEM file, the shape AdsLib's SELF_SIGNED mode expects
// (OSSL_STORE picks both objects out of the single file).
func writeCppClientCert(t *testing.T) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "cpp-tls-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create client certificate: %v", err)
	}
	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal client key: %v", err)
	}

	path := filepath.Join(t.TempDir(), "client-cert.pem")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create client cert file: %v", err)
	}
	defer f.Close()
	if err := pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		t.Fatalf("encode client cert: %v", err)
	}
	if err := pem.Encode(f, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes}); err != nil {
		t.Fatalf("encode client key: %v", err)
	}
	return path
}

// runTLSClient runs the C++ tls_client binary with the
// given arguments and returns its combined output and exit
// code. A non-zero exit code is not a test error here: the
// negative tests expect one.
func runTLSClient(t *testing.T, args ...string) (string, int) {
	t.Helper()
	bin := requireBin(t, "tls_client")
	cmd := exec.Command(bin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run tls_client: %v\n%s", err, out)
		}
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// TestCppSecureRouteEndToEnd walks the full Secure ADS
// path with the original C++ AdsLib: TLS route to the Go
// router, plain AMS hop to the Go server, read/write by
// name across the TLS socket.
func TestCppSecureRouteEndToEnd(t *testing.T) {
	certFile, keyFile := writeSecureTestCert(t)
	fingerprint := secureCertFingerprint(t, certFile, keyFile)

	_, plainPortB, tlsPortB := startSecureRouter(t, secureRouterBNetIDStr, &router.TlsConnConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		CertFile:    certFile,
		KeyFile:     keyFile,
	})
	startSecureServer(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(plainPortB)))

	clientCert := writeCppClientCert(t)
	gateway := net.JoinHostPort("127.0.0.1", strconv.Itoa(tlsPortB))

	out, code := runTLSClient(t, secureRouterBNetIDStr, gateway, clientCert, fingerprint)
	if code != 0 {
		t.Fatalf("tls_client exit = %d, want 0:\n%s", code, out)
	}
	for _, want := range []string{
		"PASS: TLS route + port open",
		"DEVICE-NAME: " + secureServerName,
		"DEVICE-VERSION: v1.1 b1000",
		"STATE: ads=5 dev=0", // ADSSTATE_RUN, device state 0
		"READ: 42",
		"READBACK: 7",
		"RESULT: OK",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("tls_client output missing %q:\n%s", want, out)
		}
	}
}

// TestCppSecureRouteWrongFingerprintRefused checks that
// AdsLib's client-side fingerprint pin rejects the Go
// router's certificate when the pinned value does not
// match — the route never comes up.
func TestCppSecureRouteWrongFingerprintRefused(t *testing.T) {
	certFile, keyFile := writeSecureTestCert(t)
	fingerprint := secureCertFingerprint(t, certFile, keyFile)

	_, _, tlsPortB := startSecureRouter(t, secureRouterBNetIDStr, &router.TlsConnConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		CertFile:    certFile,
		KeyFile:     keyFile,
	})

	clientCert := writeCppClientCert(t)
	gateway := net.JoinHostPort("127.0.0.1", strconv.Itoa(tlsPortB))
	wrong := fmt.Sprintf("%x", [32]byte{}) // 64 zeros: valid shape, wrong value

	out, code := runTLSClient(t, secureRouterBNetIDStr, gateway, clientCert, wrong)
	if code == 0 {
		t.Fatalf("tls_client with wrong fingerprint should fail, got 0:\n%s", out)
	}
	if !strings.Contains(out, "ROUTE-FAIL") {
		t.Errorf("want ROUTE-FAIL marker, got:\n%s", out)
	}
}

// TestCppSecureRouteCredentials covers the S4 credential
// exchange from the C++ side: AdsLib sets
// FLAG_FORCE_PWD_CHECK when a username is given, so good
// creds serve and bad ones are refused at the exchange.
func TestCppSecureRouteCredentials(t *testing.T) {
	certFile, keyFile := writeSecureTestCert(t)
	fingerprint := secureCertFingerprint(t, certFile, keyFile)

	_, plainPortB, tlsPortB := startSecureRouter(t, secureRouterBNetIDStr, &router.TlsConnConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		CertFile:    certFile,
		KeyFile:     keyFile,
		AllowedUsers: []router.TlsUserConfig{
			{Username: "admin", Password: "secret"},
		},
	})
	startSecureServer(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(plainPortB)))

	clientCert := writeCppClientCert(t)
	gateway := net.JoinHostPort("127.0.0.1", strconv.Itoa(tlsPortB))

	// Accepted creds: full round trip through the route.
	out, code := runTLSClient(t, secureRouterBNetIDStr, gateway, clientCert,
		fingerprint, "admin", "secret")
	if code != 0 {
		t.Fatalf("tls_client with good creds: exit = %d, want 0:\n%s", code, out)
	}
	if !strings.Contains(out, "READ: 42") {
		t.Errorf("good-creds run missing READ: 42:\n%s", out)
	}

	// Wrong password: refused at the TlsConnectInfo exchange.
	out, code = runTLSClient(t, secureRouterBNetIDStr, gateway, clientCert,
		fingerprint, "admin", "wrong")
	if code == 0 {
		t.Fatalf("tls_client with wrong password should fail, got 0:\n%s", out)
	}
	if !strings.Contains(out, "ROUTE-FAIL") {
		t.Errorf("want ROUTE-FAIL marker for wrong password, got:\n%s", out)
	}
}
