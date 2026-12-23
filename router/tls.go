package router

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

// TlsUser is one inbound-authorized credential pair for the TLS listener
// (SECURE_ADS_SPEC.md §12.2 Servers[].AllowedUsers). Plaintext storage in
// the config file is documented and user-accepted (§4.2 exposure note, §13
// S4); comparisons are constant-time.
type TlsUser struct {
	Username string
	Password string
}

// TlsConfig holds the TLS configuration for a router connection or inbound
// listener. It mirrors the C++ TlsConfig semantics (SECURE_ADS_SPEC.md §11).
type TlsConfig struct {
	// Mode is the TLS authentication mode: "SelfSigned", "SharedCA", or "".
	// Empty means TLS is disabled.
	Mode string

	// Fingerprint is the expected SHA-256 fingerprint (hex) for SelfSigned mode.
	// Must be exactly 64 hex characters (32 bytes).
	Fingerprint string

	// CertFile and KeyFile are PEM certificate and private key files for
	// SharedCA mode (client cert) or for the inbound TLS listener (server cert).
	CertFile string
	KeyFile  string

	// CaFile is the PEM CA certificate file for SharedCA mode (verifying peers).
	CaFile string

	// IgnoreCn skips hostname verification (SharedCA mode with CA pool).
	IgnoreCn bool

	// Username and Password are optional credentials sent in TlsConnectInfo
	// when FLAG_ADD_REMOTE is set.
	Username string
	Password string

	// AllowedUsers lists the inbound credentials the TLS listener accepts
	// when a client requests a forced password check (FLAG_FORCE_PWD_CHECK,
	// SECURE_ADS_SPEC.md §13 S4). When non-empty it is authoritative;
	// otherwise the single Username/Password pair above is used as the
	// fallback. Wrong or missing credentials are refused with
	// TlsErrBadUserOrPwd (error code 4).
	AllowedUsers []TlsUser

	// Hostname is the hostname to send in TlsConnectInfo. If empty, uses
	// the local hostname.
	Hostname string
}

// Validate checks the TlsConfig for consistency and returns an error if
// invalid. Mirrors the C++ TlsConfig::Validate() semantics.
func (tc *TlsConfig) Validate() error {
	if tc == nil {
		return fmt.Errorf("tls config is nil")
	}
	if tc.Mode == "" {
		return fmt.Errorf("tls mode is empty (TLS disabled)")
	}

	switch tc.Mode {
	case "SelfSigned":
		if tc.Fingerprint == "" {
			return fmt.Errorf("self-signed mode requires fingerprint")
		}
		if len(tc.Fingerprint) != 64 {
			return fmt.Errorf("fingerprint must be 64 hex characters (32 bytes)")
		}

	case "SharedCA":
		if tc.CaFile == "" {
			return fmt.Errorf("shared CA mode requires ca_file")
		}
		if _, err := os.Stat(tc.CaFile); err != nil {
			return fmt.Errorf("ca_file not accessible: %w", err)
		}

	default:
		return fmt.Errorf("unknown tls mode: %s (expected SelfSigned or SharedCA)", tc.Mode)
	}

	return nil
}

// LoadCACert loads the CA certificate from CaFile and returns a cert pool.
func (tc *TlsConfig) LoadCACert() (*x509.CertPool, error) {
	if tc.CaFile == "" {
		return nil, fmt.Errorf("ca_file not set")
	}

	pem, err := os.ReadFile(tc.CaFile)
	if err != nil {
		return nil, fmt.Errorf("read ca_file: %w", err)
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("failed to parse ca_file as PEM")
	}

	return pool, nil
}

// LoadKeyPair loads the certificate and key from CertFile and KeyFile.
func (tc *TlsConfig) LoadKeyPair() (tls.Certificate, error) {
	if tc.CertFile == "" || tc.KeyFile == "" {
		return tls.Certificate{}, fmt.Errorf("cert_file and key_file required")
	}

	cert, err := tls.LoadX509KeyPair(tc.CertFile, tc.KeyFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load key pair: %w", err)
	}

	return cert, nil
}

// TLSPolicy returns the crypto/tls.Config for this TlsConfig, suitable for
// use as a client or server. The caller must set ServerName for clients.
func (tc *TlsConfig) TLSPolicy() (*tls.Config, error) {
	if err := tc.Validate(); err != nil {
		return nil, err
	}

	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS13,
	}

	switch tc.Mode {
	case "SelfSigned":
		// SelfSigned mode: skip verification, use fingerprint post-handshake.
		cfg.InsecureSkipVerify = true

	case "SharedCA":
		// SharedCA mode: verify against CA pool, optionally skip hostname.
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
