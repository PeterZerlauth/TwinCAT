package router

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadCACert covers the CA-file PEM loader and
// its error paths.
func TestLoadCACert(t *testing.T) {
	certFile, _ := writeSelfSignedCert(t)

	tc := &TlsConfig{CaFile: certFile}
	pool, err := tc.LoadCACert()
	if err != nil {
		t.Fatalf("LoadCACert: %v", err)
	}
	if pool == nil {
		t.Fatal("LoadCACert: nil pool")
	}

	empty := &TlsConfig{}
	if _, err := empty.LoadCACert(); err == nil {
		t.Error("LoadCACert without CaFile: want error")
	}

	missing := &TlsConfig{CaFile: filepath.Join(t.TempDir(), "none.pem")}
	if _, err := missing.LoadCACert(); err == nil {
		t.Error("LoadCACert with missing file: want error")
	}

	bad := filepath.Join(t.TempDir(), "bad.pem")
	if err := os.WriteFile(bad, []byte("not a cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	garbage := &TlsConfig{CaFile: bad}
	if _, err := garbage.LoadCACert(); err == nil {
		t.Error("LoadCACert with garbage PEM: want error")
	}
}

// TestLoadKeyPair covers the cert/key loader and its
// error paths.
func TestLoadKeyPair(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)

	tc := &TlsConfig{CertFile: certFile, KeyFile: keyFile}
	cert, err := tc.LoadKeyPair()
	if err != nil {
		t.Fatalf("LoadKeyPair: %v", err)
	}
	if len(cert.Certificate) == 0 || cert.PrivateKey == nil {
		t.Errorf("LoadKeyPair: incomplete certificate: %+v", cert)
	}

	empty := &TlsConfig{}
	if _, err := empty.LoadKeyPair(); err == nil {
		t.Error("LoadKeyPair without files: want error")
	}

	missing := &TlsConfig{CertFile: certFile, KeyFile: filepath.Join(t.TempDir(), "none.key")}
	if _, err := missing.LoadKeyPair(); err == nil {
		t.Error("LoadKeyPair with missing key: want error")
	}
}

// TestLoadPfxKeyPair covers the PKCS#12 identity loader:
// the committed testdata fixture, wrong password, missing
// file.
func TestLoadPfxKeyPair(t *testing.T) {
	pfx := filepath.Join("testdata", "test.p12")

	tc := &TlsConfig{PfxFile: pfx, PfxPassword: "testpw"}
	cert, err := tc.LoadKeyPair()
	if err != nil {
		t.Fatalf("LoadKeyPair: %v", err)
	}
	if len(cert.Certificate) == 0 || cert.PrivateKey == nil {
		t.Errorf("LoadKeyPair: incomplete certificate: %+v", cert)
	}
	if cert.Leaf == nil || cert.Leaf.Subject.CommonName != "ads-router-test" {
		t.Errorf("LoadKeyPair: unexpected leaf: %v", cert.Leaf)
	}

	bad := &TlsConfig{PfxFile: pfx, PfxPassword: "wrong"}
	if _, err := bad.LoadKeyPair(); err == nil {
		t.Error("LoadKeyPair with wrong password: want error")
	}

	missing := &TlsConfig{PfxFile: filepath.Join(t.TempDir(), "none.p12"), PfxPassword: "x"}
	if _, err := missing.LoadKeyPair(); err == nil {
		t.Error("LoadKeyPair with missing pfx: want error")
	}
}

// TestTlsPfxValidate covers PfxFile validation: mutual
// exclusion with the PEM pair and the existence check.
func TestTlsPfxValidate(t *testing.T) {
	pfx := filepath.Join("testdata", "test.p12")
	base := TlsConfig{Mode: modeSelfSigned, Fingerprint: strings.Repeat("ab", 32)}

	base.PfxFile = pfx
	if err := base.Validate(); err != nil {
		t.Errorf("Validate with PfxFile: %v", err)
	}

	both := base
	both.CertFile = "x.pem"
	both.KeyFile = "y.key"
	if err := both.Validate(); err == nil {
		t.Error("Validate with PfxFile + PEM pair: want error")
	}

	missing := base
	missing.PfxFile = filepath.Join(t.TempDir(), "none.p12")
	if err := missing.Validate(); err == nil {
		t.Error("Validate with missing pfx: want error")
	}
}
