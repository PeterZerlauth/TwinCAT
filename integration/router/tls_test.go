// Secure ADS (TLS) end-to-end tests: the full router↔router secure path
// driven by the Go client over plain local TCP (SECURE_ADS_SPEC.md §10.1 —
// the client stays plain to its local router; TLS terminates between the
// routers):
//
//	client (Go) -> RouterA (plain 127.0.0.1:ephemeral)
//	               |  Secure ADS route: TLS + fingerprint pinning
//	               v
//	RouterB (TLS listener) -> Go server (:851)
//
// RouterB is built through router.NewRouter from a JSON config file — the
// same path cmd/adsrouter uses — so the tests also cover the on-disk TLS
// config shape (AmsRouter.Tls / AllowedUsers). A successful round trip is
// itself proof TLS was used: a plain conn to the TLS listener never
// completes the handshake, so the route would stay dead and every request
// would fail with ErrMissingRoute. These tests run in the default `go test
// ./...` pass (no C++ toolchain needed).
package integration

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
	// secureRouterBNetIDStr is the remote router's AMS identity — the NetId
	// the server behind it registers under and the client addresses.
	secureRouterBNetIDStr = "192.168.100.20.1.1"

	// secureRouterA2NetIDStr is a second local router identity (used by the
	// credentials test for its rejecting route).
	secureRouterA2NetIDStr = "192.168.100.11.1.1"

	// secureServerPort is the AMS port the Go server behind RouterB
	// registers (outside the client pool, like a real PLC runtime).
	secureServerPort = 851

	// secureServerName is the Go server's device name.
	secureServerName = "SECURETESTSERVER"
)

// writeSecureTestCert generates a self-signed ECDSA P-256 cert+key in a temp
// dir and returns their paths. It mirrors the router package's test-only
// helper, which is not importable from here.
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

// secureCertFingerprint returns the hex SHA-256 fingerprint of the key pair
// in certFile/keyFile — what a SelfSigned-mode peer pins
// (SECURE_ADS_SPEC.md §7.2).
func secureCertFingerprint(t *testing.T, certFile, keyFile string) string {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("load key pair: %v", err)
	}
	sum := sha256.Sum256(pair.Certificate[0])
	return fmt.Sprintf("%x", sum)
}

// secureFreePort returns a TCP port that is free at the time of the call.
// The listener is closed immediately; the small TOCTOU window is covered by
// the retry in startSecureRouter.
func secureFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

// startSecureRouter writes a JSON router config for the remote router
// (plain listener + Secure ADS TLS listener with the given TLS identity and
// optional inbound credentials) and starts it via router.NewRouter — the
// config-file path cmd/adsrouter uses. It returns the running router and
// its bound plain/TLS ports (the test dials 127.0.0.1 explicitly because the
// config's ":port" listen form reports a wildcard address). Bind failures
// from the reserve-then-bind TOCTOU window are retried with fresh ports.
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
			// Port taken between reserve and bind: retry with fresh ones.
			// Each attempt builds a new Router, so Stop's terminal
			// semantics are not an issue.
			_ = r.Stop()
			continue
		}
		t.Cleanup(func() { _ = r.Stop() })
		return r, tcpPort, tlsPort
	}
	t.Fatal("secure router did not bind after 5 attempts")
	return nil, 0, 0
}

// startSecureServer creates the Go server (one writable DINT symbol),
// registers it with the remote router over plain local TCP — exactly how a
// server on RouterB's own machine registers — and starts serving.
func startSecureServer(t *testing.T, addr string) *server.Server {
	t.Helper()

	s := server.NewServer(secureServerName, secureServerPort)
	if _, err := s.Table().Add("MAIN.nCounter", ads.DTDInt, []byte{42, 0, 0, 0}, true); err != nil {
		t.Fatalf("Add MAIN.nCounter: %v", err)
	}

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	t.Cleanup(func() { conn.Close() })

	// Register must finish before Serve starts: both read the same conn.
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return s
}

// newSecureClient dials RouterA (plain local TCP — the client side of
// Secure ADS stays plain, SECURE_ADS_SPEC.md §10.1) and binds the server
// behind RouterB.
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

// TestSecureRouterRouteEndToEnd walks the full Secure ADS path: the Go
// client over plain TCP to RouterA, RouterA's fingerprint-pinned TLS route
// (handshake + TlsConnectInfo exchange) to RouterB, and RouterB's dispatch
// to the local Go server — then the response back the same way. Read,
// Write and the device-info/state commands all round-trip (SECURE_ADS_SPEC.md
// §13 S1/S3).
func TestSecureRouterRouteEndToEnd(t *testing.T) {
	certFile, keyFile := writeSecureTestCert(t)
	fingerprint := secureCertFingerprint(t, certFile, keyFile)

	_, plainPortB, tlsPortB := startSecureRouter(t, secureRouterBNetIDStr, &router.TlsConnConfig{
		Mode:        "SelfSigned",
		Fingerprint: fingerprint,
		CertFile:    certFile,
		KeyFile:     keyFile,
	})
	startSecureServer(t, net.JoinHostPort("127.0.0.1", fmt.Sprint(plainPortB)))

	// RouterA: the local router with one Secure ADS route to RouterB.
	rA := startRouter(t, parseNetID(t, routerNetIDStr))
	gateway := net.JoinHostPort("127.0.0.1", fmt.Sprint(tlsPortB))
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
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if st.AdsState != ads.StateRun {
		t.Errorf("state = %+v, want AdsState %d (run)", st, ads.StateRun)
	}

	// Typed read of the server's symbol, then write + read-back: the data
	// path crosses the TLS route in both directions.
	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}
	if err := c.Write("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	v, err = c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read after write = %#v, want int32(7)", v)
	}
}

// TestSecureRouteWrongFingerprintRefused checks the client-side pin on the
// route: a RouterA configured with the wrong fingerprint must not accept
// RouterB's cert, so the route never comes up and every request through it
// fails fast with ErrMissingRoute (SECURE_ADS_SPEC.md §7.2).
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
	gateway := net.JoinHostPort("127.0.0.1", fmt.Sprint(tlsPortB))
	wrong := fmt.Sprintf("%x", [32]byte{}) // 64 zeros: valid shape, wrong value
	err := rA.AddRouteWithTLS(parseNetID(t, secureRouterBNetIDStr), gateway, &router.TlsConfig{
		Mode:        "SelfSigned",
		Fingerprint: wrong,
	})
	if err == nil {
		t.Fatal("route with wrong fingerprint should fail its initial dial")
	}

	// The route stays registered (dial failures are not fatal); requests
	// through it must fail fast with ErrMissingRoute, not hang.
	c := newSecureClient(t, rA.Address(), secureRouterBNetIDStr)
	_, err = c.Read("MAIN.nCounter")
	if !errors.Is(err, ads.ErrMissingRoute) {
		t.Fatalf("read through bad-fingerprint route = %v, want ErrMissingRoute", err)
	}
}

// TestSecureRouteCredentials covers the S4 credential exchange over the
// full path: RouterB's TLS listener accepts only the configured AllowedUsers
// pair. A route presenting matching credentials completes the TlsConnectInfo
// exchange and serves traffic; a route presenting a wrong password is
// refused at the exchange (error code 4) and its requests fail with
// ErrMissingRoute.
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
	startSecureServer(t, net.JoinHostPort("127.0.0.1", fmt.Sprint(plainPortB)))
	gateway := net.JoinHostPort("127.0.0.1", fmt.Sprint(tlsPortB))
	targetNetID := parseNetID(t, secureRouterBNetIDStr)

	// Accepted credentials: full round trip through the secure route.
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
	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read with good creds: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}

	// Wrong password: refused at the TlsConnectInfo exchange (TlsErrBadUserOrPwd),
	// so the route never comes up and requests fail with ErrMissingRoute.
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
	_, err = c2.Read("MAIN.nCounter")
	if !errors.Is(err, ads.ErrMissingRoute) {
		t.Fatalf("read with bad creds = %v, want ErrMissingRoute", err)
	}
}
