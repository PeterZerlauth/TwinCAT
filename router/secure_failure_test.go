package router

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/logging"
)

// syncBuf is a mutex-guarded buffer capturing logs that
// router goroutines emit.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns the captured content so far.
func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// WaitFor polls until substr shows up in the buffer.
func (b *syncBuf) WaitFor(t *testing.T, substr string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(b.String(), substr) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("log never contained %q; got:\n%s", substr, b.String())
}

// TestSecureFailureLoggedHandshake: a client failing the
// TLS handshake logs the dedicated failure event.
func TestSecureFailureLoggedHandshake(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	var buf syncBuf
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.tlsConfig = &TlsConfig{Mode: "SelfSigned", CertFile: certFile, KeyFile: keyFile}
	r.tlsPort = freeTestPort(t)
	r.log = logging.NewWriter(&buf, slog.LevelDebug)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", r.tlsPort))
	if err != nil {
		t.Fatal(err)
	}
	// Garbage bytes: the server handshake must fail.
	if _, err := c.Write([]byte("not a TLS handshake at all")); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()

	buf.WaitFor(t, "secure connection failed")
	buf.WaitFor(t, "handshake")
}

// TestSecureFailureLoggedConnectInfo: a refused
// TlsConnectInfo logs the dedicated failure event.
func TestSecureFailureLoggedConnectInfo(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	var buf syncBuf
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.tlsConfig = &TlsConfig{
		Mode:         "SelfSigned",
		CertFile:     certFile,
		KeyFile:      keyFile,
		AllowedUsers: []TlsUser{{Username: "ok", Password: "pw"}},
	}
	r.tlsPort = freeTestPort(t)
	r.log = logging.NewWriter(&buf, slog.LevelDebug)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", r.tlsPort), &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// Wrong credentials with the password check flagged.
	req := ads.TlsConnectInfo{
		NetId:    remoteNetId,
		Hostname: "test-client",
		Username: "nope",
		Password: "wrong",
		Flags:    ads.FlagSelfSigned | ads.FlagForcePwdChk,
	}
	if _, err := conn.Write(req.Encode()); err != nil {
		t.Fatal(err)
	}
	resp, err := readTlsConnectInfo(conn)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error != ads.TlsErrBadUserOrPwd {
		t.Fatalf("connect info error = %d, want %d", resp.Error, ads.TlsErrBadUserOrPwd)
	}

	buf.WaitFor(t, "secure connection failed")
	buf.WaitFor(t, "connect-info")
}
