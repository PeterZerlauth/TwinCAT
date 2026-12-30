package router

import (
	"crypto"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"golang.org/x/crypto/pkcs12"
)

// TLS config modes (TlsConfig.Mode).
const (
	modeSelfSigned = "SelfSigned"
	modeSharedCA   = "SharedCA"
)

// TlsUser is one inbound-authorized credential pair.
type TlsUser struct {
	Username string
	Password string
}

// TlsConfig holds the TLS configuration for a conn
// or inbound listener.
type TlsConfig struct {
	// Mode is the TLS auth mode: SelfSigned, SharedCA,
	// or empty (TLS disabled).
	Mode string

	// Fingerprint is the expected SHA-256 hex in
	// SelfSigned mode (64 hex chars).
	Fingerprint string

	// CertFile and KeyFile are PEM cert and key files
	// (client or server cert).
	CertFile string
	KeyFile  string

	// PfxFile and PfxPassword load the identity from a
	// PKCS#12 (.pfx/.p12) file instead of the PEM pair.
	PfxFile     string
	PfxPassword string

	// CaFile is the PEM CA file for SharedCA mode.
	CaFile string

	// IgnoreCn skips hostname verification.
	IgnoreCn bool

	// Username and Password are optional TlsConnectInfo
	// credentials.
	Username string
	Password string

	// AllowedUsers lists the credentials the TLS
	// listener accepts; authoritative over the pair.
	AllowedUsers []TlsUser

	// Hostname is the name sent in TlsConnectInfo;
	// empty means the local hostname.
	Hostname string
}

// Validate checks the TlsConfig for consistency.
func (tc *TlsConfig) Validate() error {
	if tc == nil {
		return errors.New("tls config is nil")
	}
	if tc.Mode == "" {
		return errors.New("tls mode is empty (TLS disabled)")
	}
	// PKCS#12 replaces the PEM pair; mixing both is a
	// config error, not a precedence rule.
	if tc.PfxFile != "" {
		if tc.CertFile != "" || tc.KeyFile != "" {
			return errors.New("PfxFile is mutually exclusive with CertFile/KeyFile")
		}
		if _, err := os.Stat(tc.PfxFile); err != nil {
			return fmt.Errorf("PfxFile not accessible: %w", err)
		}
	}

	switch tc.Mode {
	case modeSelfSigned:
		if tc.Fingerprint == "" {
			return errors.New("self-signed mode requires fingerprint")
		}
		// ParseHex tolerates ':' and ' ' separators, the
		// way fingerprint output is usually pasted.
		sum, err := ads.ParseHex(tc.Fingerprint)
		if err != nil || len(sum) != 32 {
			return errors.New("fingerprint must be 64 hex characters (32 bytes)")
		}

	case modeSharedCA:
		if tc.CaFile == "" {
			return errors.New("shared CA mode requires ca_file")
		}
		if _, err := os.Stat(tc.CaFile); err != nil {
			return fmt.Errorf("ca_file not accessible: %w", err)
		}

	default:
		return fmt.Errorf("unknown tls mode: %s (expected SelfSigned or SharedCA)", tc.Mode)
	}

	return nil
}

// LoadCACert loads the CA certificate into a pool.
func (tc *TlsConfig) LoadCACert() (*x509.CertPool, error) {
	if tc.CaFile == "" {
		return nil, errors.New("ca_file not set")
	}

	pem, err := os.ReadFile(tc.CaFile)
	if err != nil {
		return nil, fmt.Errorf("read ca_file: %w", err)
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("failed to parse ca_file as PEM")
	}

	return pool, nil
}

// LoadKeyPair loads the certificate and key.
func (tc *TlsConfig) LoadKeyPair() (tls.Certificate, error) {
	if tc.PfxFile != "" {
		return loadPfxKeyPair(tc.PfxFile, tc.PfxPassword)
	}
	if tc.CertFile == "" || tc.KeyFile == "" {
		return tls.Certificate{}, errors.New("cert_file and key_file required")
	}

	cert, err := tls.LoadX509KeyPair(tc.CertFile, tc.KeyFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load key pair: %w", err)
	}

	return cert, nil
}

// loadPfxKeyPair reads a PKCS#12 identity file into a
// tls.Certificate.
func loadPfxKeyPair(path, password string) (tls.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("read pfx file: %w", err)
	}
	key, cert, err := pkcs12.Decode(data, password)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("pkcs12: %w", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return tls.Certificate{}, fmt.Errorf("pkcs12: key type %T is not a signer", key)
	}
	return tls.Certificate{
		Certificate: [][]byte{cert.Raw},
		PrivateKey:  signer,
		Leaf:        cert,
	}, nil
}

// hasIdentity reports whether a cert identity is
// configured (PKCS#12 or a PEM cert/key pair).
func (tc *TlsConfig) hasIdentity() bool {
	return tc.PfxFile != "" || (tc.CertFile != "" && tc.KeyFile != "")
}

// TLSPolicy returns the tls.Config for this
// TlsConfig. Callers set ServerName for clients.
func (tc *TlsConfig) TLSPolicy() (*tls.Config, error) {
	if err := tc.Validate(); err != nil {
		return nil, err
	}

	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS13,
	}

	switch tc.Mode {
	case modeSelfSigned:
		// A self-signed cert has no CA chain; pin it by
		// SHA-256 fingerprint during the handshake instead.
		cfg.InsecureSkipVerify = true
		cfg.VerifyPeerCertificate = verifyPeerFingerprint(tc.Fingerprint)

		// TwinCAT SSC identifies the peer by its cert,
		// so present one when configured (the reference
		// client always sends certFile in this mode).
		if tc.hasIdentity() {
			cert, err := tc.LoadKeyPair()
			if err != nil {
				return nil, err
			}
			cfg.Certificates = []tls.Certificate{cert}
		}

	case modeSharedCA:
		// Verify against the CA pool.
		pool, err := tc.LoadCACert()
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = pool

		if tc.IgnoreCn {
			applyChainOnlyVerification(cfg)
		}

		// Load client cert if provided.
		if tc.hasIdentity() {
			cert, err := tc.LoadKeyPair()
			if err != nil {
				return nil, err
			}
			cfg.Certificates = []tls.Certificate{cert}
		}
	}

	return cfg, nil
}

// applyChainOnlyVerification verifies the peer chain
// against the pool, skipping the hostname check.
func applyChainOnlyVerification(cfg *tls.Config) {
	cfg.InsecureSkipVerify = true
	cfg.VerifyPeerCertificate = verifyPeerChain(cfg.RootCAs)
}

// verifyPeerFingerprint pins the peer certificate
// by SHA-256 fingerprint, during the handshake.
func verifyPeerFingerprint(want string) func([][]byte, [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return errors.New("tls: no peer certificate")
		}
		sum := sha256.Sum256(rawCerts[0])
		match, err := ads.FingerprintMatches(sum[:], want)
		if err != nil {
			return fmt.Errorf("tls: fingerprint comparison: %w", err)
		}
		if !match {
			return fmt.Errorf("tls: fingerprint mismatch: got %s, want %s",
				hex.EncodeToString(sum[:]), want)
		}
		return nil
	}
}

// verifyPeerChain verifies the peer certificate
// chain against roots, skipping the hostname check.
func verifyPeerChain(roots *x509.CertPool) func([][]byte, [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return errors.New("tls: no peer certificate")
		}
		leaf, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return fmt.Errorf("tls: parse peer certificate: %w", err)
		}
		opts := x509.VerifyOptions{Roots: roots}
		if len(rawCerts) > 1 {
			inter := x509.NewCertPool()
			for _, raw := range rawCerts[1:] {
				c, err := x509.ParseCertificate(raw)
				if err != nil {
					return fmt.Errorf("tls: parse peer intermediate: %w", err)
				}
				inter.AddCert(c)
			}
			opts.Intermediates = inter
		}
		// DNSName is left unset: the hostname check is skipped.
		if _, err := leaf.Verify(opts); err != nil {
			return fmt.Errorf("tls: peer certificate not trusted by CA: %w", err)
		}
		return nil
	}
}
