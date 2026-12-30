package router

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// End-to-end tests for the Secure ADS TLS listener.

// freeTestPort returns a TCP port free right now.
// Closed at once; the TOCTOU window is fine here.
func freeTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listen addr type %T, want *net.TCPAddr", ln.Addr())
	}
	port := addr.Port
	ln.Close()
	return port
}

// certFingerprint returns the hex SHA-256 fingerprint.
func certFingerprint(t *testing.T, certFile, keyFile string) string {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("load key pair: %v", err)
	}
	sum := sha256.Sum256(pair.Certificate[0])
	return hex.EncodeToString(sum[:])
}

// tlsHandshakeClient dials TLS and verifies the cert.
// Then runs the client half of the TlsConnectInfo.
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

// readFrameSecure reads one headerless AoE frame.
func readFrameSecure(t *testing.T, r io.Reader) (ads.Header, []byte) {
	t.Helper()
	hdr, payload, err := ads.DecodeFrameSecure(r)
	if err != nil {
		t.Fatalf("read secure frame: %v", err)
	}
	return hdr, payload
}

// startServerTLS registers a port and answers "pong".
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

// TestTLSListenerEndToEnd: full TLS server path.
// Handshake, TlsConnectInfo, ports, frames.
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

	// TLS conns get a pool port at accept; no PortConnect.
	// Requests may claim any source port, AdsLib-style.
	cli := tlsHandshakeClient(t, addr, remoteNetId, fingerprint)
	const srcPort = uint16(30050)

	// Data frame → router → server port → "pong" back.
	dataPay := []byte("tls-read")
	dataReq := requestHeader(ads.CmdRead, 42, testNetId, 851, srcPort, dataPay)
	if _, err := cli.Write(ads.EncodeFrameSecure(dataReq, dataPay)); err != nil {
		t.Fatalf("request write: %v", err)
	}
	hdr, payload := readFrameSecure(t, cli)
	if hdr.StateFlags != ads.StateFlagResponse || hdr.InvokeId != 42 || hdr.ErrorCode != 0 {
		t.Fatalf("response header = %+v", hdr)
	}
	if hdr.TargetPort != srcPort || hdr.SourcePort != 851 {
		t.Fatalf("response ports = %d→%d, want %d→851", hdr.SourcePort, hdr.TargetPort, srcPort)
	}
	if string(payload) != "pong" {
		t.Fatalf("response payload = %q, want %q", payload, "pong")
	}
}

// TestTLSListenerRefusesBadFingerprint: client pin.
// A wrong fingerprint must not match the cert.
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

	// A wrong (all-zero) fingerprint must not match.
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

// TestRunStartsTLSListener: the blocking Run path opens
// the Secure ADS listener like Start does (regression:
// Run used to skip startTLSListener, so config-driven
// routers never served Secure ADS).
func TestRunStartsTLSListener(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	fingerprint := certFingerprint(t, certFile, keyFile)

	tcpPort, tlsPort := freeTestPort(t), freeTestPort(t)
	cfgPath := filepath.Join(t.TempDir(), "router.json")
	cfg := fmt.Sprintf(`{
  "AmsRouter": {
    "Name": "run-tls-test",
    "NetId": "192.168.0.33.1.1",
    "TcpPort": %d,
    "TlsPort": %d,
    "Tls": {
      "Mode": "SelfSigned",
      "Fingerprint": "%s",
      "CertFile": %q,
      "KeyFile": %q
    }
  }
}`, tcpPort, tlsPort, fingerprint, certFile, keyFile)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	r, err := NewRouter(cfgPath)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	go func() { _ = r.Run() }()
	t.Cleanup(func() { _ = r.Stop() })

	addr := fmt.Sprintf("127.0.0.1:%d", tlsPort)
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := tls.Dial("tcp", addr, &tls.Config{
			InsecureSkipVerify: true,
			MinVersion:         tls.VersionTLS12,
		})
		if err == nil {
			conn.Close()
			return // listener up and handshaking
		}
		if time.Now().After(deadline) {
			t.Fatalf("TLS listener never came up: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
