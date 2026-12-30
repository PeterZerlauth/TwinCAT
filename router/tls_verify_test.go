package router

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

// makeTestCA generates a self-signed CA cert and key.
// cn and serial are varied per CA so subjects and
// serials stay unique (Go's x509 cache is keyed on them).
func makeTestCA(t *testing.T, cn string, serial int64) (der []byte, key *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(serial),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err = x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	return der, key
}

// makeTestLeaf signs a server leaf cert with parent.
func makeTestLeaf(t *testing.T, parentDER []byte, parentKey *ecdsa.PrivateKey, cn string, serial int64) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}
	parent, err := x509.ParseCertificate(parentDER)
	if err != nil {
		t.Fatalf("parse parent: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(serial),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatalf("create leaf cert: %v", err)
	}
	return der
}

// makeTestIntermediate signs a CA cert with parent,
// producing a true intermediate for chain building.
func makeTestIntermediate(t *testing.T, parentDER []byte, parentKey *ecdsa.PrivateKey, cn string, serial int64) (der []byte, key *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate intermediate key: %v", err)
	}
	parent, err := x509.ParseCertificate(parentDER)
	if err != nil {
		t.Fatalf("parse parent: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(serial),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err = x509.CreateCertificate(rand.Reader, &tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatalf("create intermediate cert: %v", err)
	}
	return der, key
}

// TestVerifyPeerChain: CA-signed accepted, rest refused.
func TestVerifyPeerChain(t *testing.T) {
	caDER, caKey := makeTestCA(t, "root-ca", 1)
	roots := x509.NewCertPool()
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA: %v", err)
	}
	roots.AddCert(caCert)

	verify := verifyPeerChain(roots)

	// A leaf signed by the CA is accepted.
	leaf := makeTestLeaf(t, caDER, caKey, "leaf.example", 2)
	if err := verify([][]byte{leaf}, nil); err != nil {
		t.Errorf("CA-signed leaf rejected: %v", err)
	}

	// A leaf reached through an intermediate is accepted.
	interDER, interKey := makeTestIntermediate(t, caDER, caKey, "inter-ca", 3)
	leafViaInter := makeTestLeaf(t, interDER, interKey, "via-inter.example", 4)
	if err := verify([][]byte{leafViaInter, interDER}, nil); err != nil {
		t.Errorf("intermediate-signed leaf rejected: %v", err)
	}

	// A self-signed cert from a different CA is refused.
	otherDER, _ := makeTestCA(t, "other-ca", 5)
	if err := verify([][]byte{otherDER}, nil); err == nil {
		t.Error("untrusted self-signed cert accepted, want refusal")
	}

	// An empty chain is refused.
	if err := verify(nil, nil); err == nil {
		t.Error("empty chain accepted, want refusal")
	}

	// Garbage DER is refused.
	if err := verify([][]byte{{0xDE, 0xAD, 0xBE, 0xEF}}, nil); err == nil {
		t.Error("garbage DER accepted, want refusal")
	}
}

// TestVerifyPeerFingerprint: pin matches and refuses.
func TestVerifyPeerFingerprint(t *testing.T) {
	caDER, _ := makeTestCA(t, "fp-ca", 10)
	sum := sha256.Sum256(caDER)
	want := hex.EncodeToString(sum[:])

	verify := verifyPeerFingerprint(want)
	if err := verify([][]byte{caDER}, nil); err != nil {
		t.Errorf("matching fingerprint rejected: %v", err)
	}

	verifyWrong := verifyPeerFingerprint(strings.Repeat("00", 32))
	if err := verifyWrong([][]byte{caDER}, nil); err == nil {
		t.Error("non-matching fingerprint accepted, want refusal")
	}

	if err := verify(nil, nil); err == nil {
		t.Error("empty chain accepted, want refusal")
	}
}

// TestTLSPolicyVerifiers: the policy wires the verifiers.
func TestTLSPolicyVerifiers(t *testing.T) {
	caFile, _ := writeSelfSignedCert(t)

	// SelfSigned pins by fingerprint during the handshake.
	ss := &TlsConfig{Mode: "SelfSigned", Fingerprint: strings.Repeat("ab", 32)}
	cfg, err := ss.TLSPolicy()
	if err != nil {
		t.Fatalf("SelfSigned TLSPolicy: %v", err)
	}
	if cfg.VerifyPeerCertificate == nil {
		t.Error("SelfSigned: VerifyPeerCertificate not set")
	}

	// SharedCA without IgnoreCn keeps the default verification.
	ca := &TlsConfig{Mode: "SharedCA", CaFile: caFile}
	cfg, err = ca.TLSPolicy()
	if err != nil {
		t.Fatalf("SharedCA TLSPolicy: %v", err)
	}
	if cfg.VerifyPeerCertificate != nil {
		t.Error("SharedCA: VerifyPeerCertificate should be nil without IgnoreCn")
	}

	// SharedCA with IgnoreCn verifies the chain, skips hostname.
	ign := &TlsConfig{Mode: "SharedCA", CaFile: caFile, IgnoreCn: true}
	cfg, err = ign.TLSPolicy()
	if err != nil {
		t.Fatalf("SharedCA+IgnoreCn TLSPolicy: %v", err)
	}
	if cfg.VerifyPeerCertificate == nil {
		t.Error("SharedCA+IgnoreCn: VerifyPeerCertificate not set")
	}
}

// startPlainTLSServer handshakes conns on a TLS listener.
func startPlainTLSServer(t *testing.T, certFile, keyFile string) string {
	t.Helper()
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("load key pair: %v", err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handshakeAndClose(c)
		}
	}()
	return ln.Addr().String()
}

// handshakeAndClose runs the server handshake, then closes.
func handshakeAndClose(c net.Conn) {
	defer c.Close()
	if tc, ok := c.(*tls.Conn); ok {
		_ = tc.Handshake()
	}
}

// TestTLSPolicySelfSignedHandshake: pin check over dial.
// Accepts the pinned cert, refuses any other fingerprint.
func TestTLSPolicySelfSignedHandshake(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	addr := startPlainTLSServer(t, certFile, keyFile)

	tc := &TlsConfig{Mode: "SelfSigned", Fingerprint: certFingerprint(t, certFile, keyFile)}
	cfg, err := tc.TLSPolicy()
	if err != nil {
		t.Fatalf("TLSPolicy: %v", err)
	}
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatalf("pinned handshake: %v", err)
	}
	conn.Close()

	bad := &TlsConfig{Mode: "SelfSigned", Fingerprint: strings.Repeat("00", 32)}
	cfg, err = bad.TLSPolicy()
	if err != nil {
		t.Fatalf("TLSPolicy: %v", err)
	}
	if conn, err := tls.Dial("tcp", addr, cfg); err == nil {
		conn.Close()
		t.Error("wrong fingerprint accepted, want refusal")
	}
}

// TestTLSPolicySelfSignedClientCert: SSC presents a
// client cert when configured (TwinCAT identifies the
// peer by its cert).
func TestTLSPolicySelfSignedClientCert(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	tc := &TlsConfig{
		Mode:        "SelfSigned",
		Fingerprint: certFingerprint(t, certFile, keyFile),
		CertFile:    certFile,
		KeyFile:     keyFile,
	}
	cfg, err := tc.TLSPolicy()
	if err != nil {
		t.Fatalf("TLSPolicy: %v", err)
	}
	if len(cfg.Certificates) != 1 {
		t.Errorf("Certificates = %d, want 1", len(cfg.Certificates))
	}

	// Without cert/key the policy stays valid and silent.
	nc := &TlsConfig{Mode: "SelfSigned", Fingerprint: strings.Repeat("ab", 32)}
	cfg, err = nc.TLSPolicy()
	if err != nil {
		t.Fatalf("TLSPolicy without cert: %v", err)
	}
	if len(cfg.Certificates) != 0 {
		t.Errorf("Certificates = %d, want 0", len(cfg.Certificates))
	}
}

// TestTLSPolicySharedCAHandshake: chain vs hostname.
// IgnoreCn skips the hostname; the chain still verifies.
func TestTLSPolicySharedCAHandshake(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	addr := startPlainTLSServer(t, certFile, keyFile)

	// IgnoreCn: chain verifies, hostname does not. The
	// cert doubles as its own CA (shared self-signed cert).
	ic := &TlsConfig{Mode: "SharedCA", CaFile: certFile, IgnoreCn: true}
	cfg, err := ic.TLSPolicy()
	if err != nil {
		t.Fatalf("TLSPolicy: %v", err)
	}
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatalf("IgnoreCn handshake: %v", err)
	}
	conn.Close()

	// Without IgnoreCn: the cert's CN is test-router and
	// it carries no SANs, so dialing the IP must refuse.
	nc := &TlsConfig{Mode: "SharedCA", CaFile: certFile}
	cfg, err = nc.TLSPolicy()
	if err != nil {
		t.Fatalf("TLSPolicy: %v", err)
	}
	if conn, err := tls.Dial("tcp", addr, cfg); err == nil {
		conn.Close()
		t.Error("hostname mismatch accepted without IgnoreCn, want refusal")
	}
}
