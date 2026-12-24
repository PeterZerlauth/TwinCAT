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

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Server-side TLS support (Secure ADS S3). The inbound half mirrors the
// client exchangeTlsConnectInfo in route.go: after the TLS handshake the
// peer sends a length-prefixed TlsConnectInfo request, this side validates
// it and answers with FLAG_RESPONSE|FLAG_AMS_ALLOWED. Secure frames carry
// no 6-byte AMS/TCP header (headerless framing).

// readTlsConnectInfo reads one length-prefixed TlsConnectInfo message from
// conn: a 2-byte little-endian total length followed by (totalLen-2) body
// bytes. It is the server twin of the client's response read.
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

// authorizeTlsConnectInfo validates a received request and decides whether
// to allow the AMS connection. It returns the error code to report (0 =
// allow). Mirrors the C++ TlsSocket authorization: credentials are checked
// when the client requests a forced password check; the mode determines
// whether a peer certificate is required.
func authorizeTlsConnectInfo(req ads.TlsConnectInfo, cfg *TlsConfig) uint8 {
	if cfg == nil {
		return ads.TlsErrUnknownCert
	}
	switch cfg.Mode {
	case "SelfSigned":
		// Fingerprint pinning is the client's job (it pins the server's
		// cert). The server just allows, optionally checking credentials.
	case "SharedCA":
		// Peer certificate verification happens in the TLS handshake
		// (ClientAuth + RootCAs); reaching here means the peer presented
		// a cert the CA pool accepted.
	default:
		return ads.TlsErrUnsupportedVer
	}

	// Credential check when the client forces it (SECURE_ADS_SPEC.md
	// §13 S4): a configured AllowedUsers list is authoritative, otherwise
	// the single Username/Password pair is the fallback. Comparisons are
	// constant-time.
	if req.Flags&ads.FlagForcePwdChk != 0 && !credentialsOk(req, cfg) {
		return ads.TlsErrBadUserOrPwd
	}
	return ads.TlsErrNone
}

// credentialsOk reports whether the request's credentials are accepted by
// the listener config. An AllowedUsers list, when present, is
// authoritative; the single Username/Password pair is the fallback. Every
// candidate is compared without early exit so the timing does not leak
// which entry matched.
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

// credentialMatch returns 1 when both the username and the password equal
// the expected pair, using constant-time comparison (crypto/subtle).
func credentialMatch(gotUser, gotPwd, wantUser, wantPwd string) int {
	u := subtle.ConstantTimeCompare([]byte(gotUser), []byte(wantUser))
	p := subtle.ConstantTimeCompare([]byte(gotPwd), []byte(wantPwd))
	return u & p
}

// handleTlsConnectInfoServer runs the server half of the TlsConnectInfo
// exchange on an already-handshaked TLS conn: read the request, authorize,
// and write the length-prefixed response. cfg supplies the server identity
// and (for SharedCA) the client-verification settings already applied during
// the handshake.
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
	// Echo self-signed flag so the client can confirm the mode.
	if cfg != nil && cfg.Mode == "SelfSigned" {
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

// hostnameOrDefault returns the configured hostname or the local host name.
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

// serverTLSPolicy builds the crypto/tls.Config for the inbound TLS listener
// from a server-side TlsConfig. It presents the configured certificate and,
// for SharedCA, requests and verifies client certificates against the CA
// pool.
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
	if cfg.Mode == "SharedCA" {
		pool, err := cfg.LoadCACert()
		if err != nil {
			return nil, err
		}
		tlsCfg.ClientCAs = pool
		tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return tlsCfg, nil
}
