package router

import (
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// Server-side TLS (Secure ADS S3). Secure frames are
// headerless (no AMS/TCP header).

// readTlsConnectInfo reads one TlsConnectInfo
// request; the message is length-prefixed.
func readTlsConnectInfo(r io.Reader) (ads.TlsConnectInfo, error) {
	var lenBuf [2]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return ads.TlsConnectInfo{}, fmt.Errorf("read tls connect info length: %w", err)
	}
	totalLen := int(binary.LittleEndian.Uint16(lenBuf[:]))
	if totalLen < 64 {
		return ads.TlsConnectInfo{}, fmt.Errorf("tls connect info too short: %d", totalLen)
	}
	body := make([]byte, totalLen-2)
	if _, err := io.ReadFull(r, body); err != nil {
		return ads.TlsConnectInfo{}, fmt.Errorf("read tls connect info body: %w", err)
	}
	full := append(lenBuf[:], body...)
	info, err := ads.DecodeTlsConnectInfo(full)
	if err != nil {
		return ads.TlsConnectInfo{}, err
	}
	return info, nil
}

// authorizeTlsConnectInfo validates a request and returns
// the error code to report (0 = allow).
func authorizeTlsConnectInfo(req ads.TlsConnectInfo, cfg *TlsConfig) uint8 {
	if cfg == nil {
		return ads.TlsErrUnknownCert
	}
	switch cfg.Mode {
	case modeSelfSigned:
		// Fingerprint pinning is the client's job; the
		// server just allows.
	case modeSharedCA:
		// Peer cert verification happened in the TLS
		// handshake (ClientAuth + RootCAs).
	default:
		return ads.TlsErrUnsupportedVer
	}

	// Check credentials when the client forces it
	// (FLAG_FORCE_PWD_CHECK); comparisons constant-time.
	if req.Flags&ads.FlagForcePwdChk != 0 && !credentialsOk(req, cfg) {
		return ads.TlsErrBadUserOrPwd
	}
	return ads.TlsErrNone
}

// credentialsOk checks the request's credentials.
// AllowedUsers is authoritative, else the pair.
func credentialsOk(req ads.TlsConnectInfo, cfg *TlsConfig) bool {
	if len(cfg.AllowedUsers) > 0 {
		ok := 0
		for _, u := range cfg.AllowedUsers {
			ok |= credentialMatch(req.Username, req.Password, u.Username, u.Password)
		}
		return ok == 1
	}
	return credentialMatch(req.Username, req.Password, cfg.Username, cfg.Password) == 1
}

// credentialMatch returns 1 when user and password
// match, using constant-time comparison.
func credentialMatch(gotUser, gotPwd, wantUser, wantPwd string) int {
	u := subtle.ConstantTimeCompare([]byte(gotUser), []byte(wantUser))
	p := subtle.ConstantTimeCompare([]byte(gotPwd), []byte(wantPwd))
	return u & p
}

// handleTlsConnectInfoServer runs the server half
// of the TlsConnectInfo exchange on a TLS conn.
func handleTlsConnectInfoServer(conn net.Conn, localNetId ads.NetId, cfg *TlsConfig) error {
	req, err := readTlsConnectInfo(conn)
	if err != nil {
		return err
	}

	errCode := authorizeTlsConnectInfo(req, cfg)

	resp := ads.TlsConnectInfo{
		Error:    errCode,
		Flags:    ads.FlagResponse | ads.FlagAmsAllowed,
		NetId:    localNetId,
		Hostname: hostnameOrDefault(cfg),
	}
	// Echo the self-signed flag for the client.
	if cfg != nil && cfg.Mode == modeSelfSigned {
		resp.Flags |= ads.FlagSelfSigned
	}
	if errCode != ads.TlsErrNone {
		// On refusal, do not advertise AMS-allowed.
		resp.Flags &^= ads.FlagAmsAllowed
	}

	if _, err := conn.Write(resp.Encode()); err != nil {
		return fmt.Errorf("write tls connect info response: %w", err)
	}
	if errCode != ads.TlsErrNone {
		return fmt.Errorf("tls connect info refused: error code %d", errCode)
	}
	return nil
}

// hostnameOrDefault returns the local host name
// if no hostname is configured.
func hostnameOrDefault(cfg *TlsConfig) string {
	if cfg != nil && cfg.Hostname != "" {
		return cfg.Hostname
	}
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

// serverTLSPolicy builds the inbound listener's
// tls.Config; client-cert policy is mode-dependent.
func serverTLSPolicy(cfg *TlsConfig) (*tls.Config, error) {
	if cfg == nil {
		return nil, errors.New("router: server tls config is nil")
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, errors.New("router: server tls requires cert_file and key_file")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load server key pair: %w", err)
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		MaxVersion:   tls.VersionTLS13,
	}
	switch cfg.Mode {
	case modeSharedCA:
		pool, err := cfg.LoadCACert()
		if err != nil {
			return nil, err
		}
		tlsCfg.ClientCAs = pool
		tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
	case modeSelfSigned:
		// TwinCAT asks for a client cert in self-signed
		// mode but has no way to verify it.
		tlsCfg.ClientAuth = tls.RequestClientCert
	}
	return tlsCfg, nil
}
