package router

import (
	"encoding/binary"
	"io"
	"net"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// readTlsConnectInfoMsg reads one length-prefixed TlsConnectInfo message from r.
func readTlsConnectInfoMsg(t *testing.T, r net.Conn) ads.TlsConnectInfo {
	t.Helper()
	var lenBuf [2]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		t.Fatalf("read length: %v", err)
	}
	totalLen := int(binary.LittleEndian.Uint16(lenBuf[:]))
	if totalLen < 64 {
		t.Fatalf("message too short: %d", totalLen)
	}
	rest := make([]byte, totalLen-2)
	if _, err := io.ReadFull(r, rest); err != nil {
		t.Fatalf("read body: %v", err)
	}
	info, err := ads.DecodeTlsConnectInfo(append(lenBuf[:], rest...))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return info
}

// writeTlsConnectInfoMsg writes one length-prefixed TlsConnectInfo message to w.
func writeTlsConnectInfoMsg(t *testing.T, w net.Conn, info ads.TlsConnectInfo) {
	t.Helper()
	if _, err := w.Write(info.Encode()); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestExchangeTlsConnectInfoSuccess(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	localNetId := ads.NetId{0x01, 0x02, 0x03, 0x04, 0x05, 0x06}
	cfg := &TlsConfig{Mode: "SelfSigned", Hostname: "testhost"}

	var gotReq ads.TlsConnectInfo
	done := make(chan struct{})
	go func() {
		defer close(done)
		gotReq = readTlsConnectInfoMsg(t, server)
		// Answer with a valid response.
		writeTlsConnectInfoMsg(t, server, ads.TlsConnectInfo{
			Flags: ads.FlagResponse | ads.FlagAmsAllowed,
			NetId: localNetId,
		})
	}()

	if err := exchangeTlsConnectInfo(client, localNetId, cfg); err != nil {
		t.Fatalf("exchange: %v", err)
	}
	<-done

	// Verify the request the client sent.
	if gotReq.NetId != localNetId {
		t.Errorf("request NetId = %v, want %v", gotReq.NetId, localNetId)
	}
	if gotReq.Hostname != "testhost" {
		t.Errorf("request Hostname = %q, want testhost", gotReq.Hostname)
	}
	if gotReq.Flags&ads.FlagSelfSigned == 0 {
		t.Errorf("request Flags missing FLAG_SELF_SIGNED for SelfSigned mode: %#x", gotReq.Flags)
	}
	if gotReq.Flags&ads.FlagResponse != 0 {
		t.Errorf("request must not set FLAG_RESPONSE")
	}
}

func TestExchangeTlsConnectInfoCredentialFlags(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	cfg := &TlsConfig{
		Mode:     "SelfSigned",
		Hostname: "h",
		Username: "user",
		Password: "pass",
	}

	var gotReq ads.TlsConnectInfo
	done := make(chan struct{})
	go func() {
		defer close(done)
		gotReq = readTlsConnectInfoMsg(t, server)
		writeTlsConnectInfoMsg(t, server, ads.TlsConnectInfo{
			Flags: ads.FlagResponse | ads.FlagAmsAllowed,
		})
	}()

	if err := exchangeTlsConnectInfo(client, ads.NetId{}, cfg); err != nil {
		t.Fatalf("exchange: %v", err)
	}
	<-done

	want := ads.FlagAddRemote | ads.FlagIPAddr | ads.FlagIgnoreCn | ads.FlagForcePwdChk
	if gotReq.Flags&want != want {
		t.Errorf("request Flags = %#x, want credential flags %#x set", gotReq.Flags, want)
	}
	if gotReq.Username != "user" {
		t.Errorf("request Username = %q, want user", gotReq.Username)
	}
	if gotReq.Password != "pass" {
		t.Errorf("request Password = %q, want pass", gotReq.Password)
	}
}

func TestExchangeTlsConnectInfoResponseRejection(t *testing.T) {
	tests := []struct {
		name string
		resp ads.TlsConnectInfo
	}{
		{"error code set", ads.TlsConnectInfo{Flags: ads.FlagResponse | ads.FlagAmsAllowed, Error: ads.TlsErrBadUserOrPwd}},
		{"missing FLAG_RESPONSE", ads.TlsConnectInfo{Flags: ads.FlagAmsAllowed}},
		{"missing FLAG_AMS_ALLOWED", ads.TlsConnectInfo{Flags: ads.FlagResponse}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()

			go func() {
				readTlsConnectInfoMsg(t, server)
				writeTlsConnectInfoMsg(t, server, tt.resp)
			}()

			err := exchangeTlsConnectInfo(client, ads.NetId{}, &TlsConfig{Mode: "SelfSigned"})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tt.name)
			}
		})
	}
}
