// Secure ADS (TLS) end-to-end tests: TLS terminates
// between the routers; the client side stays plain.
package integration

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

const (
	// secureRouterBNetIDStr: remote router's AMS NetId.
	secureRouterBNetIDStr = "192.168.100.20.1.1"

	// secureRouterA2NetIDStr: second local router,
	// used by the credentials test.
	secureRouterA2NetIDStr = "192.168.100.11.1.1"

	// secureServerPort is the Go server's AMS port.
	secureServerPort = 851

	// secureServerName is the Go server's device name.
	secureServerName = "SECURETESTSERVER"
)

// writeSecureTestCert writes a self-signed ECDSA
// P-256 cert+key to a temp dir, returning paths.
func writeSecureTestCert(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	dir := t.TempDir()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "secure-test-router"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}

	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")

	certOut, err := os.Create(certFile)
	if err != nil {
		t.Fatalf("create cert file: %v", err)
	}
	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		t.Fatalf("encode cert: %v", err)
	}
	certOut.Close()

	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyOut, err := os.Create(keyFile)
	if err != nil {
		t.Fatalf("create key file: %v", err)
	}
	if err := pem.Encode(keyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes}); err != nil {
		t.Fatalf("encode key: %v", err)
	}
	keyOut.Close()

	return certFile, keyFile
}

// secureCertFingerprint returns the hex SHA-256
// fingerprint of the certFile/keyFile pair.
func secureCertFingerprint(t *testing.T, certFile, keyFile string) string {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("load key pair: %v", err)
	}
	sum := sha256.Sum256(pair.Certificate[0])
	return hex.EncodeToString(sum[:])
}

// secureFreePort returns a TCP port free right now;
// startSecureRouter retries past the TOCTOU window.
func secureFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listen addr type %T, want *net.TCPAddr", ln.Addr())
	}
	port := addr.Port
	ln.Close()
	return port
}

// startSecureRouter starts the remote router from a
// JSON config, retrying past bind races.
func startSecureRouter(t *testing.T, netIDStr string, tlsConn *router.TlsConnConfig) (r *router.Router, tcpPort, tlsPort int) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "router.json")

	for attempt := 0; attempt < 5; attempt++ {
		tcpPort, tlsPort = secureFreePort(t), secureFreePort(t)

		cfg := router.RouterConfig{}
		cfg.AmsRouter.Name = "SECURE-TEST-B"
		cfg.AmsRouter.NetId = netIDStr
		cfg.AmsRouter.TcpPort = tcpPort
		cfg.AmsRouter.TlsPort = tlsPort
		cfg.AmsRouter.Tls = tlsConn
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("marshal router config: %v", err)
		}
		if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
			t.Fatalf("write router config: %v", err)
		}

		r, err := router.NewRouter(cfgPath)
		if err != nil {
			t.Fatalf("NewRouter: %v", err)
		}
		if err := r.Start(); err != nil {
			// Port taken between reserve and bind: retry.
			_ = r.Stop()
			continue
		}
		t.Cleanup(func() { _ = r.Stop() })
		return r, tcpPort, tlsPort
	}
	t.Fatal("secure router did not bind after 5 attempts")
	return nil, 0, 0
}

// startSecureServer creates a Go server with one DINT
// symbol, registers it over plain TCP, and serves.
func startSecureServer(t *testing.T, addr string) *server.Server {
	t.Helper()

	s := server.NewServer(secureServerName, secureServerPort)
	if _, err := s.Table().Add("MAIN.nCounter", symbol.DINT, []byte{42, 0, 0, 0}, true); err != nil {
		t.Fatalf("Add MAIN.nCounter: %v", err)
	}

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	t.Cleanup(func() { conn.Close() })

	// Register before Serve: both read the same conn.
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return s
}

// newSecureClient dials RouterA over plain TCP and
// binds the server behind RouterB.
func newSecureClient(t *testing.T, routerAAddr, targetNetIDStr string) *client.Client {
	t.Helper()
	c, err := client.Dial(routerAAddr)
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(targetNetIDStr, secureServerPort); err != nil {
		t.Fatalf("client connect: %v", err)
	}
	return c
}

// TestSecureRouterRouteEndToEnd walks the full Secure
// ADS path: read/write/info/state over a TLS route.
func TestSecureRouterRouteEndToEnd(t *testing.T) {
	certFile, keyFile := writeSecureTestCert(t)
	fingerprint := secureCertFingerprint(t, certFile, keyFile)

	_, plainPortB, tlsPortB := startSecureRouter(t, secureRouterBNetIDStr, &router.TlsConnConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		CertFile:    certFile,
		KeyFile:     keyFile,
	})
	startSecureServer(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(plainPortB)))

	// RouterA: local router, one TLS route to RouterB.
	rA := startRouter(t, parseNetID(t, routerNetIDStr))
	gateway := net.JoinHostPort("127.0.0.1", strconv.Itoa(tlsPortB))
	err := rA.AddRouteWithTLS(parseNetID(t, secureRouterBNetIDStr), gateway, &router.TlsConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
	})
	if err != nil {
		t.Fatalf("AddRouteWithTLS: %v", err)
	}
	if n := rA.RouteCount(); n != 1 {
		t.Fatalf("RouteCount = %d, want 1", n)
	}

	c := newSecureClient(t, rA.Address(), secureRouterBNetIDStr)

	// Device info and state from the server behind RouterB.
	info, err := c.ReadDeviceInfo()
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if info.Name != secureServerName {
		t.Errorf("device name = %q, want %q", info.Name, secureServerName)
	}
	st, err := c.ReadState()
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	if st.AdsState != ads.StateRun {
		t.Errorf("state = %+v, want AdsState %d (run)", st, ads.StateRun)
	}

	// Read, then write + read-back across the TLS route.
	v, err := c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}
	if err := c.WriteAny("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	v, err = c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read after write = %#v, want int32(7)", v)
	}
}

// TestSecureRouteWrongFingerprintRefused checks the
// client-side pin: bad fingerprint, ErrTlsSend.
func TestSecureRouteWrongFingerprintRefused(t *testing.T) {
	certFile, keyFile := writeSecureTestCert(t)
	fingerprint := secureCertFingerprint(t, certFile, keyFile)

	_, _, tlsPortB := startSecureRouter(t, secureRouterBNetIDStr, &router.TlsConnConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		CertFile:    certFile,
		KeyFile:     keyFile,
	})

	rA := startRouter(t, parseNetID(t, routerNetIDStr))
	gateway := net.JoinHostPort("127.0.0.1", strconv.Itoa(tlsPortB))
	wrong := fmt.Sprintf("%x", [32]byte{}) // 64 zeros: valid shape, wrong value
	err := rA.AddRouteWithTLS(parseNetID(t, secureRouterBNetIDStr), gateway, &router.TlsConfig{
		Mode:        "SelfSigned",
		Fingerprint: wrong,
	})
	if err == nil {
		t.Fatal("route with wrong fingerprint should fail its initial dial")
	}

	// Route stays registered; requests fail fast with
	// ErrTlsSend, not hang.
	c := newSecureClient(t, rA.Address(), secureRouterBNetIDStr)
	_, err = c.ReadAny("MAIN.nCounter")
	if !errors.Is(err, ads.ErrTlsSend) {
		t.Fatalf("read through bad-fingerprint route = %v, want ErrTlsSend", err)
	}
}

// TestSecureRouteCredentials covers the S4 credential
// exchange: good creds serve, bad creds are refused.
func TestSecureRouteCredentials(t *testing.T) {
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
	gateway := net.JoinHostPort("127.0.0.1", strconv.Itoa(tlsPortB))
	targetNetID := parseNetID(t, secureRouterBNetIDStr)

	// Accepted creds: full round trip through the route.
	rA := startRouter(t, parseNetID(t, routerNetIDStr))
	err := rA.AddRouteWithTLS(targetNetID, gateway, &router.TlsConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		Username:    "admin",
		Password:    "secret",
	})
	if err != nil {
		t.Fatalf("AddRouteWithTLS (good creds): %v", err)
	}
	c := newSecureClient(t, rA.Address(), secureRouterBNetIDStr)
	v, err := c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read with good creds: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}

	// Wrong password: refused at the exchange; requests
	// fail with ErrTlsSend.
	rA2 := startRouter(t, parseNetID(t, secureRouterA2NetIDStr))
	err = rA2.AddRouteWithTLS(targetNetID, gateway, &router.TlsConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		Username:    "admin",
		Password:    "wrong",
	})
	if err == nil {
		t.Fatal("route with wrong password should fail its initial dial")
	}
	c2 := newSecureClient(t, rA2.Address(), secureRouterBNetIDStr)
	_, err = c2.ReadAny("MAIN.nCounter")
	if !errors.Is(err, ads.ErrTlsSend) {
		t.Fatalf("read with bad creds = %v, want ErrTlsSend", err)
	}
}
