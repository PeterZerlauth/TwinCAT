package router

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestReadTlsConnectInfo verifies the server-side length-prefixed read
// round-trips a TlsConnectInfo written with Encode().
func TestReadTlsConnectInfo(t *testing.T) {
	req := ads.TlsConnectInfo{
		NetId:    ads.NetId{10, 0, 0, 2, 1, 1},
		Hostname: "clienthost",
		Username: "alice",
		Password: "s3cret",
		Flags: ads.FlagSelfSigned | ads.FlagAddRemote | ads.FlagIPAddr |
			ads.FlagIgnoreCn | ads.FlagForcePwdChk,
	}
	info, err := readTlsConnectInfo(bytes.NewReader(req.Encode()))
	if err != nil {
		t.Fatalf("readTlsConnectInfo: %v", err)
	}
	if info.NetId != req.NetId {
		t.Errorf("NetId = %v, want %v", info.NetId, req.NetId)
	}
	if info.Hostname != req.Hostname {
		t.Errorf("Hostname = %q, want %q", info.Hostname, req.Hostname)
	}
	if info.Username != req.Username || info.Password != req.Password {
		t.Errorf("creds = %q/%q, want %q/%q", info.Username, info.Password, req.Username, req.Password)
	}
	if info.Flags != req.Flags {
		t.Errorf("Flags = %#x, want %#x", info.Flags, req.Flags)
	}
}

// TestReadTlsConnectInfoTooShort verifies a declared length below the 64-byte
// fixed part is rejected.
func TestReadTlsConnectInfoTooShort(t *testing.T) {
	buf := []byte{10, 0} // total length 10 < 64
	if _, err := readTlsConnectInfo(bytes.NewReader(buf)); err == nil {
		t.Error("expected error for short length, got nil")
	}
}

// TestAuthorizeTlsConnectInfo covers the mode and credential authorization
// matrix.
func TestAuthorizeTlsConnectInfo(t *testing.T) {
	empty := ads.TlsConnectInfo{}

	// SelfSigned allows (fingerprint pinning is the client's job).
	ss := &TlsConfig{Mode: "SelfSigned"}
	if code := authorizeTlsConnectInfo(empty, ss); code != ads.TlsErrNone {
		t.Errorf("SelfSigned: code = %d, want %d", code, ads.TlsErrNone)
	}
	// SharedCA allows (peer cert verified during handshake).
	ca := &TlsConfig{Mode: "SharedCA"}
	if code := authorizeTlsConnectInfo(empty, ca); code != ads.TlsErrNone {
		t.Errorf("SharedCA: code = %d, want %d", code, ads.TlsErrNone)
	}
	// nil config is refused.
	if code := authorizeTlsConnectInfo(empty, nil); code != ads.TlsErrUnknownCert {
		t.Errorf("nil cfg: code = %d, want %d", code, ads.TlsErrUnknownCert)
	}
	// Unknown mode is refused.
	bad := &TlsConfig{Mode: "Bogus"}
	if code := authorizeTlsConnectInfo(empty, bad); code != ads.TlsErrUnsupportedVer {
		t.Errorf("bogus mode: code = %d, want %d", code, ads.TlsErrUnsupportedVer)
	}

	// Credential check when the client forces a password check.
	cred := &TlsConfig{Mode: "SharedCA", Username: "user", Password: "pass"}
	good := ads.TlsConnectInfo{Flags: ads.FlagForcePwdChk, Username: "user", Password: "pass"}
	if code := authorizeTlsConnectInfo(good, cred); code != ads.TlsErrNone {
		t.Errorf("good creds: code = %d, want %d", code, ads.TlsErrNone)
	}
	wrongPwd := ads.TlsConnectInfo{Flags: ads.FlagForcePwdChk, Username: "user", Password: "nope"}
	if code := authorizeTlsConnectInfo(wrongPwd, cred); code != ads.TlsErrBadUserOrPwd {
		t.Errorf("wrong password: code = %d, want %d", code, ads.TlsErrBadUserOrPwd)
	}
	// No forced check -> credentials ignored.
	noCheck := ads.TlsConnectInfo{Username: "anyone", Password: "anything"}
	if code := authorizeTlsConnectInfo(noCheck, cred); code != ads.TlsErrNone {
		t.Errorf("no forced check: code = %d, want %d", code, ads.TlsErrNone)
	}
}

// TestHandleTlsConnectInfoServer runs the full server half over a net.Pipe:
// the client writes a request, the handler authorizes and writes a response
// carrying FLAG_RESPONSE|FLAG_AMS_ALLOWED (and FLAG_SELF Signed for that mode).
func TestHandleTlsConnectInfoServer(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	cfg := &TlsConfig{Mode: "SelfSigned", Hostname: "serverhost"}
	localNetId := ads.NetId{10, 0, 0, 1, 1, 1}
	req := ads.TlsConnectInfo{
		NetId:    ads.NetId{10, 0, 0, 2, 1, 1},
		Hostname: "clienthost",
		Flags:    ads.FlagSelfSigned,
	}

	respCh := make(chan ads.TlsConnectInfo, 1)
	errCh := make(chan error, 1)
	go func() {
		if _, err := clientConn.Write(req.Encode()); err != nil {
			errCh <- err
			return
		}
		info, err := readTlsConnectInfo(clientConn)
		if err != nil {
			errCh <- err
			return
		}
		respCh <- info
	}()

	if err := handleTlsConnectInfoServer(serverConn, localNetId, cfg); err != nil {
		t.Fatalf("handleTlsConnectInfoServer: %v", err)
	}
	select {
	case err := <-errCh:
		t.Fatalf("client side: %v", err)
	case resp := <-respCh:
		if resp.Error != ads.TlsErrNone {
			t.Errorf("response Error = %d, want %d", resp.Error, ads.TlsErrNone)
		}
		if resp.Flags&ads.FlagResponse == 0 {
			t.Error("response missing FLAG_RESPONSE")
		}
		if resp.Flags&ads.FlagAmsAllowed == 0 {
			t.Error("response missing FLAG_AMS_ALLOWED")
		}
		if resp.Flags&ads.FlagSelfSigned == 0 {
			t.Error("SelfSigned response missing FLAG_SELF_SIGNED")
		}
		if resp.NetId != localNetId {
			t.Errorf("response NetId = %v, want %v", resp.NetId, localNetId)
		}
	}
}

// TestHandleTlsConnectInfoServerRefusal verifies that a forced credential
// mismatch is refused: the handler returns an error and the response drops
// FLAG_AMS_ALLOWED.
func TestHandleTlsConnectInfoServerRefusal(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	cfg := &TlsConfig{Mode: "SharedCA", Username: "user", Password: "pass"}
	localNetId := ads.NetId{10, 0, 0, 1, 1, 1}
	req := ads.TlsConnectInfo{
		NetId:    ads.NetId{10, 0, 0, 2, 1, 1},
		Username: "user",
		Password: "WRONG",
		Flags:    ads.FlagForcePwdChk,
	}

	respCh := make(chan ads.TlsConnectInfo, 1)
	go func() {
		clientConn.Write(req.Encode())
		if info, err := readTlsConnectInfo(clientConn); err == nil {
			respCh <- info
		}
	}()

	err := handleTlsConnectInfoServer(serverConn, localNetId, cfg)
	if err == nil {
		t.Fatal("expected refusal error, got nil")
	}
	select {
	case resp := <-respCh:
		if resp.Flags&ads.FlagAmsAllowed != 0 {
			t.Error("refused response should not set FLAG_AMS_ALLOWED")
		}
		if resp.Flags&ads.FlagResponse == 0 {
			t.Error("refused response should still set FLAG_RESPONSE")
		}
		if resp.Error != ads.TlsErrBadUserOrPwd {
			t.Errorf("response Error = %d, want %d", resp.Error, ads.TlsErrBadUserOrPwd)
		}
	default:
		// The client may not have read yet; the handler error is the
		// authoritative assertion here.
		t.Log("client had not read the refusal response in time (handler error already asserted)")
	}
}

// writeSelfSignedCert generates a self-signed ECDSA cert+key in a temp dir
// and returns their paths. Used to exercise serverTLSPolicy.
func writeSelfSignedCert(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	dir := t.TempDir()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-router"},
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

// TestServerTLSPolicy verifies the inbound-listener TLS policy builder:
// nil/missing-config errors, a valid key pair loads, and the TLS version
// bounds are pinned to 1.2–1.3.
func TestServerTLSPolicy(t *testing.T) {
	if _, err := serverTLSPolicy(nil); err == nil {
		t.Error("nil config should error")
	}
	if _, err := serverTLSPolicy(&TlsConfig{Mode: "SelfSigned"}); err == nil {
		t.Error("missing cert/key should error")
	}

	certFile, keyFile := writeSelfSignedCert(t)
	tlsCfg, err := serverTLSPolicy(&TlsConfig{Mode: "SelfSigned", CertFile: certFile, KeyFile: keyFile})
	if err != nil {
		t.Fatalf("serverTLSPolicy: %v", err)
	}
	if len(tlsCfg.Certificates) != 1 {
		t.Errorf("Certificates = %d, want 1", len(tlsCfg.Certificates))
	}
	if tlsCfg.MinVersion != tls.VersionTLS12 || tlsCfg.MaxVersion != tls.VersionTLS13 {
		t.Errorf("version bounds = %d/%d, want TLS1.2/TLS1.3", tlsCfg.MinVersion, tlsCfg.MaxVersion)
	}
}
