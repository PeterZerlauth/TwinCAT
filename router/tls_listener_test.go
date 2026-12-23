package router

import (
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// End-to-end tests for the Secure ADS server listener (S3): the full path
// from a TLS dial through the TlsConnectInfo exchange, port allocation, and
// headerless frame serving, with real crypto and real conns.

// freeTestPort returns a TCP port that is free at the time of the call. The
// listener is closed immediately; the small TOCTOU window is acceptable in
// tests (the same pattern the ephemeral ":0" listener uses, made explicit
// because the TLS listener needs a concrete port).
func freeTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

// certFingerprint returns the hex SHA-256 fingerprint of the key pair in
// certFile/keyFile — what a SelfSigned-mode client pins (SECURE_ADS_SPEC.md
// §7.2).
func certFingerprint(t *testing.T, certFile, keyFile string) string {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("load key pair: %v", err)
	}
	sum := sha256.Sum256(pair.Certificate[0])
	return fmt.Sprintf("%x", sum)
}

// tlsHandshakeClient dials the router's TLS listener, verifies the server
// certificate fingerprint, and runs the client half of the TlsConnectInfo
// exchange (SECURE_ADS_SPEC.md §3). It returns the handshaked conn.
func tlsHandshakeClient(t *testing.T, addr string, netId ads.NetId, fingerprint string) *tls.Conn {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{
		InsecureSkipVerify: true, // fingerprint pinning replaces chain verification
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("tls dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		t.Fatal("no peer certificate")
	}
	sum := sha256.Sum256(certs[0].Raw)
	match, err := ads.FingerprintMatches(sum[:], fingerprint)
	if err != nil || !match {
		t.Fatalf("fingerprint mismatch: got %x, want %s", sum, fingerprint)
	}

	req := ads.TlsConnectInfo{NetId: netId, Hostname: "test-client", Flags: ads.FlagSelfSigned}
	if _, err := conn.Write(req.Encode()); err != nil {
		t.Fatalf("write tls connect info: %v", err)
	}
	resp, err := readTlsConnectInfo(conn)
	if err != nil {
		t.Fatalf("read tls connect info response: %v", err)
	}
	if resp.Error != ads.TlsErrNone || resp.Flags&ads.FlagAmsAllowed == 0 {
		t.Fatalf("tls connect info refused: err=%d flags=0x%04X", resp.Error, resp.Flags)
	}
	return conn
}

// readFrameSecure reads one headerless AoE frame (the TLS twin of readFrame).
func readFrameSecure(t *testing.T, r io.Reader) (ads.Header, []byte) {
	t.Helper()
	hdr, payload, err := ads.DecodeFrameSecure(r)
	if err != nil {
		t.Fatalf("read secure frame: %v", err)
	}
	return hdr, payload
}

// startServerTLS is the TLS twin of startServer: it registers a port over a
// TLS conn and answers every request frame with a "pong" payload.
func startServerTLS(t *testing.T, r *Router, addr, fingerprint string, port uint16) *tls.Conn {
	t.Helper()
	c := tlsHandshakeClient(t, addr, testNetId, fingerprint)

	payload := ads.RegisterPortRequest{NetId: r.NetId(), Port: port}.Encode()
	req := requestHeader(ads.CmdRegisterPort, 1, r.NetId(), 0, 0, payload)
	if _, err := c.Write(ads.EncodeFrameSecure(req, payload)); err != nil {
		t.Fatalf("server register write: %v", err)
	}
	hdr, resp := readFrameSecure(t, c)
	if hdr.CmdId != ads.CmdRegisterPort || hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("register response = %+v", hdr)
	}
	rr, err := ads.ParseResultResponse(resp)
	if err != nil || rr.Result != 0 {
		t.Fatalf("register result = %+v, %v; want 0", rr, err)
	}

	go func() {
		for {
			h, _, err := ads.DecodeFrameSecure(c)
			if err != nil {
				return
			}
			resp := ads.Header{
				TargetNetId: h.SourceNetId,
				TargetPort:  h.SourcePort,
				SourceNetId: r.NetId(),
				SourcePort:  port,
				CmdId:       h.CmdId,
				StateFlags:  ads.StateFlagResponse,
				InvokeId:    h.InvokeId,
				Length:      4,
			}
			if _, err := c.Write(ads.EncodeFrameSecure(resp, []byte("pong"))); err != nil {
				return
			}
		}
	}()
	return c
}

// TestTLSListenerEndToEnd walks the full Secure ADS server path: a TLS server
// conn registers a port, a TLS client conn opens a client port and sends a
// data frame, and the "pong" response travels back through the router —
// proving handshake, TlsConnectInfo, port allocation, control plane, and
// headerless frame serving all work together (SECURE_ADS_SPEC.md §13 S3).
func TestTLSListenerEndToEnd(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	fingerprint := certFingerprint(t, certFile, keyFile)

	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.tlsConfig = &TlsConfig{
		Mode:        "SelfSigned",
		CertFile:    certFile,
		KeyFile:     keyFile,
		Fingerprint: fingerprint,
	}
	r.tlsPort = freeTestPort(t)
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })

	addr := fmt.Sprintf("127.0.0.1:%d", r.tlsPort)
	startServerTLS(t, r, addr, fingerprint, 851)

	// Client conn over TLS: open a client port via the control plane.
	cli := tlsHandshakeClient(t, addr, remoteNetId, fingerprint)
	openPay := ads.OpenPortRequest{NetId: r.NetId()}.Encode()
	req := requestHeader(ads.CmdOpenPort, 1, r.NetId(), 0, 0, openPay)
	if _, err := cli.Write(ads.EncodeFrameSecure(req, openPay)); err != nil {
		t.Fatalf("open port write: %v", err)
	}
	_, resp := readFrameSecure(t, cli)
	or, err := ads.ParseOpenPortResponse(resp)
	if err != nil || or.Result != 0 {
		t.Fatalf("open port result = %+v, %v; want 0", or, err)
	}

	// Data frame → router → registered server port → "pong" back.
	dataPay := []byte("tls-read")
	dataReq := requestHeader(ads.CmdRead, 42, testNetId, 851, or.Port, dataPay)
	if _, err := cli.Write(ads.EncodeFrameSecure(dataReq, dataPay)); err != nil {
		t.Fatalf("request write: %v", err)
	}
	hdr, payload := readFrameSecure(t, cli)
	if hdr.StateFlags != ads.StateFlagResponse || hdr.InvokeId != 42 || hdr.ErrorCode != 0 {
		t.Fatalf("response header = %+v", hdr)
	}
	if hdr.TargetPort != or.Port || hdr.SourcePort != 851 {
		t.Fatalf("response ports = %d→%d, want %d→851", hdr.SourcePort, hdr.TargetPort, or.Port)
	}
	if string(payload) != "pong" {
		t.Fatalf("response payload = %q, want %q", payload, "pong")
	}
}

// TestTLSListenerRefusesBadFingerprint checks the client-side pin: a client
// configured with the wrong fingerprint must not accept the server cert.
// (The listener itself allows any TLS peer; pinning is a client decision,
// SECURE_ADS_SPEC.md §7.2.)
func TestTLSListenerRefusesBadFingerprint(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)

	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.tlsConfig = &TlsConfig{Mode: "SelfSigned", CertFile: certFile, KeyFile: keyFile}
	r.tlsPort = freeTestPort(t)
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })

	addr := fmt.Sprintf("127.0.0.1:%d", r.tlsPort)

	// A wrong (all-zero) fingerprint must not match the real server cert.
	wrong := fmt.Sprintf("%x", [32]byte{})
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("tls dial: %v", err)
	}
	defer conn.Close()
	sum := sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
	match, err := ads.FingerprintMatches(sum[:], wrong)
	if err != nil {
		t.Fatalf("fingerprint comparison: %v", err)
	}
	if match {
		t.Fatal("zero fingerprint should not match the server cert")
	}
}
