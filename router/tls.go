package router

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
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

	switch tc.Mode {
	case modeSelfSigned:
		if tc.Fingerprint == "" {
			return errors.New("self-signed mode requires fingerprint")
		}
		if len(tc.Fingerprint) != 64 {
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
	if tc.CertFile == "" || tc.KeyFile == "" {
		return tls.Certificate{}, errors.New("cert_file and key_file required")
	}

	cert, err := tls.LoadX509KeyPair(tc.CertFile, tc.KeyFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load key pair: %w", err)
	}

	return cert, nil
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
		// Verified via fingerprint post-handshake.
		cfg.InsecureSkipVerify = true

	case modeSharedCA:
		// Verify against the CA pool.
		pool, err := tc.LoadCACert()
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = pool

		if tc.IgnoreCn {
			cfg.InsecureSkipVerify = true
		}

		// Load client cert if provided.
		if tc.CertFile != "" && tc.KeyFile != "" {
			cert, err := tc.LoadKeyPair()
			if err != nil {
				return nil, err
			}
			cfg.Certificates = []tls.Certificate{cert}
		}
	}

	return cfg, nil
}
