//go:build cxx

// adstool fingerprint E2E (tag: cxx): the real tool
// reads the TLS certificate fingerprint a router
// advertises in its UDP discovery response (tag 18).
// Run: go test -tags cxx -count=1 ./internal/integration/adstool/
package integration

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
)

// writeFingerprintTestCert writes a self-signed ECDSA
// P-256 cert+key PEM pair into a temp dir and returns
// the paths plus the hex SHA-256 of the cert DER.
func writeFingerprintTestCert(t *testing.T) (certFile, keyFile, fingerprint string) {
	t.Helper()
	dir := t.TempDir()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fingerprint-test-router"},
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
	sum := sha256.Sum256(der)
	fingerprint = hex.EncodeToString(sum[:])

	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")
	certOut, err := os.Create(certFile)
	if err != nil {
		t.Fatalf("create cert file: %v", err)
	}
	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		t.Fatalf("encode cert: %v", err)
	}
	if err := certOut.Close(); err != nil {
		t.Fatalf("close cert: %v", err)
	}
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
	if err := keyOut.Close(); err != nil {
		t.Fatalf("close key: %v", err)
	}
	return certFile, keyFile, fingerprint
}

// TestAdstoolFingerprint: the real tool reads the
// fingerprint a TLS-configured router advertises and it
// must equal the SHA-256 of the router's leaf cert.
func TestAdstoolFingerprint(t *testing.T) {
	bin := adstoolBin(t)
	certFile, keyFile, wantFP := writeFingerprintTestCert(t)

	tcpPort, tlsPort := freeBinPort(t), freeBinPort(t)
	cfgPath := filepath.Join(t.TempDir(), "router.json")
	cfg := fmt.Sprintf(`{
  "AmsRouter": {
    "Name": "fingerprint-test",
    "NetId": "%s",
    "TcpPort": %d,
    "TlsPort": %d,
    "Tls": {
      "Mode": "SelfSigned",
      "Fingerprint": "%s",
      "CertFile": %q,
      "KeyFile": %q
    }
  }
}`, adstoolNetID, tcpPort, tlsPort, wantFP, certFile, keyFile)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	r, err := router.NewRouter(cfgPath)
	if err != nil {
		t.Fatalf("new router: %v", err)
	}
	// adstool hard-codes UDP 48899 for discovery.
	r.EnableUDP("127.0.0.1:48899")
	if err := r.Start(); err != nil {
		t.Fatalf("router start (is 48899 busy?): %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	out, errs, err := runAdstool(t, bin, "127.0.0.1", "fingerprint")
	if err != nil {
		t.Fatalf("fingerprint: %v\n%s", err, errs)
	}
	if got := strings.TrimSpace(out); got != wantFP {
		t.Errorf("fingerprint = %q, want %q", got, wantFP)
	}
}

// TestAdstoolFingerprintNoTls: a router without TLS
// advertises no fingerprint tag; adstool must fail.
func TestAdstoolFingerprintNoTls(t *testing.T) {
	bin := adstoolBin(t)
	netID, err := ads.ParseNetId(adstoolNetID)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	r.EnableUDP("127.0.0.1:48899")
	if err := r.Start(); err != nil {
		t.Fatalf("router start (is 48899 busy?): %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	_, errs, err := runAdstool(t, bin, "127.0.0.1", "fingerprint")
	if err == nil {
		t.Errorf("fingerprint without TLS: want error, got nil\nstderr: %s", errs)
	}
}
