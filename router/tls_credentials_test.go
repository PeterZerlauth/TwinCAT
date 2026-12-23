package router

import (
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// S4 credential tests (SECURE_ADS_SPEC.md §13 S4): inbound authorization
// against the AllowedUsers list, constant-time comparison, and the
// error-code-4 refusal path end to end.

// TestAuthorizeAllowedUsers covers the inbound credential policy: the
// AllowedUsers list is authoritative when present, the single
// Username/Password pair is the fallback, and the check only runs when the
// client forces it (FLAG_FORCE_PWD_CHECK).
func TestAuthorizeAllowedUsers(t *testing.T) {
	cfg := &TlsConfig{
		Mode:     "SelfSigned",
		Username: "fallback",
		Password: "fallback-pwd",
		AllowedUsers: []TlsUser{
			{Username: "admin", Password: "s3cret"},
			{Username: "operator", Password: "0p-pwd"},
		},
	}

	force := ads.TlsConnectInfo{Flags: ads.FlagForcePwdChk}

	// A listed pair is accepted.
	good := force
	good.Username, good.Password = "operator", "0p-pwd"
	if code := authorizeTlsConnectInfo(good, cfg); code != ads.TlsErrNone {
		t.Fatalf("listed creds: err=%d, want %d (none)", code, ads.TlsErrNone)
	}

	// A pair outside the list is refused with error code 4 — even when it
	// matches the fallback pair (the list is authoritative).
	bad := force
	bad.Username, bad.Password = "fallback", "fallback-pwd"
	if code := authorizeTlsConnectInfo(bad, cfg); code != ads.TlsErrBadUserOrPwd {
		t.Fatalf("unlisted creds: err=%d, want %d (bad user/pwd)", code, ads.TlsErrBadUserOrPwd)
	}

	// Right user, wrong password is refused.
	half := force
	half.Username, half.Password = "admin", "wrong"
	if code := authorizeTlsConnectInfo(half, cfg); code != ads.TlsErrBadUserOrPwd {
		t.Fatalf("wrong password: err=%d, want %d", code, ads.TlsErrBadUserOrPwd)
	}

	// Missing credentials under a forced check are refused.
	if code := authorizeTlsConnectInfo(force, cfg); code != ads.TlsErrBadUserOrPwd {
		t.Fatalf("missing creds: err=%d, want %d", code, ads.TlsErrBadUserOrPwd)
	}

	// Without FLAG_FORCE_PWD_CHECK the server does not police credentials.
	noCheck := ads.TlsConnectInfo{Flags: ads.FlagSelfSigned, Username: "who", Password: "care"}
	if code := authorizeTlsConnectInfo(noCheck, cfg); code != ads.TlsErrNone {
		t.Fatalf("unforced check: err=%d, want %d", code, ads.TlsErrNone)
	}

	// Fallback: no AllowedUsers list → the single pair is used.
	single := &TlsConfig{Mode: "SelfSigned", Username: "admin", Password: "pw"}
	ok := force
	ok.Username, ok.Password = "admin", "pw"
	if code := authorizeTlsConnectInfo(ok, single); code != ads.TlsErrNone {
		t.Fatalf("fallback accept: err=%d, want %d", code, ads.TlsErrNone)
	}
	no := force
	no.Username, no.Password = "admin", "nope"
	if code := authorizeTlsConnectInfo(no, single); code != ads.TlsErrBadUserOrPwd {
		t.Fatalf("fallback refuse: err=%d, want %d", code, ads.TlsErrBadUserOrPwd)
	}
}

// TestTlsConnConfigAllowedUsers checks the JSON config plumbing: the
// AllowedUsers block survives the ToRuntime conversion.
func TestTlsConnConfigAllowedUsers(t *testing.T) {
	c := &TlsConnConfig{
		Mode:     "SelfSigned",
		Username: "out-user",
		AllowedUsers: []TlsUserConfig{
			{Username: "admin", Password: "a"},
			{Username: "op", Password: "b"},
		},
	}
	rt := c.ToRuntime()
	if rt == nil {
		t.Fatal("ToRuntime returned nil")
	}
	if len(rt.AllowedUsers) != 2 {
		t.Fatalf("AllowedUsers len = %d, want 2", len(rt.AllowedUsers))
	}
	if rt.AllowedUsers[0] != (TlsUser{Username: "admin", Password: "a"}) ||
		rt.AllowedUsers[1] != (TlsUser{Username: "op", Password: "b"}) {
		t.Fatalf("AllowedUsers = %+v", rt.AllowedUsers)
	}
	if rt.Username != "out-user" {
		t.Fatalf("Username = %q, want %q", rt.Username, "out-user")
	}

	// No list configured → runtime list stays empty (fallback semantics).
	c.AllowedUsers = nil
	if rt := c.ToRuntime(); len(rt.AllowedUsers) != 0 {
		t.Fatalf("AllowedUsers = %+v, want empty", rt.AllowedUsers)
	}
}

// tlsCredsExchange dials the TLS listener, pins the fingerprint, sends a
// TlsConnectInfo request carrying the given credentials under
// FLAG_FORCE_PWD_CHECK, and returns the server's response (which may be a
// refusal). Unlike tlsHandshakeClient it does not treat a refusal as fatal.
func tlsCredsExchange(t *testing.T, addr, fingerprint string, netId ads.NetId, user, pwd string) ads.TlsConnectInfo {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("tls dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	sum := sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
	if match, err := ads.FingerprintMatches(sum[:], fingerprint); err != nil || !match {
		t.Fatalf("fingerprint mismatch: %v", err)
	}

	req := ads.TlsConnectInfo{
		NetId:    netId,
		Hostname: "cred-client",
		Flags:    ads.FlagSelfSigned | ads.FlagForcePwdChk,
		Username: user,
		Password: pwd,
	}
	if _, err := conn.Write(req.Encode()); err != nil {
		t.Fatalf("write tls connect info: %v", err)
	}
	resp, err := readTlsConnectInfo(conn)
	if err != nil {
		t.Fatalf("read tls connect info response: %v", err)
	}
	return resp
}

// TestTLSListenerCredentialRefusal walks the error-code-4 path end to end:
// a listener configured with AllowedUsers refuses a client whose password
// is wrong (TlsErrBadUserOrPwd, FLAG_AMS_ALLOWED cleared) and accepts the
// listed pair.
func TestTLSListenerCredentialRefusal(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	fingerprint := certFingerprint(t, certFile, keyFile)

	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.tlsConfig = &TlsConfig{
		Mode:         "SelfSigned",
		CertFile:     certFile,
		KeyFile:      keyFile,
		Fingerprint:  fingerprint,
		AllowedUsers: []TlsUser{{Username: "Admin", Password: "s3cret"}},
	}
	r.tlsPort = freeTestPort(t)
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })

	addr := fmt.Sprintf("127.0.0.1:%d", r.tlsPort)

	// Wrong password → error code 4, AMS not allowed.
	bad := tlsCredsExchange(t, addr, fingerprint, remoteNetId, "Admin", "wrong")
	if bad.Error != ads.TlsErrBadUserOrPwd {
		t.Fatalf("wrong pwd: error = %d, want %d", bad.Error, ads.TlsErrBadUserOrPwd)
	}
	if bad.Flags&ads.FlagAmsAllowed != 0 {
		t.Fatalf("wrong pwd: FLAG_AMS_ALLOWED set (flags=0x%04X)", bad.Flags)
	}

	// Listed pair → allowed.
	good := tlsCredsExchange(t, addr, fingerprint, remoteNetId, "Admin", "s3cret")
	if good.Error != ads.TlsErrNone || good.Flags&ads.FlagAmsAllowed == 0 {
		t.Fatalf("listed pair: error=%d flags=0x%04X, want none+allowed", good.Error, good.Flags)
	}
}
