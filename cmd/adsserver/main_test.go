package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
	"github.com/PeterZerlauth/Beckhoff/router"
)

const (
	testNetIDStr = "192.168.100.10.1.1"
	testName     = "TestAdsServer1"
	testPort     = 26000 // CUSTOMERPRIVATE range (roadmap S6 guidance)
)

func TestReservedPortWarning(t *testing.T) {
	// User-server ranges per Beckhoff: 25000-25999 CUSTOMER,
	// 26000-26999 CUSTOMERPRIVATE; below 25000 is reserved for Beckhoff
	// servers (infosys.beckhoff.com tc3_ads.net).
	for _, port := range []int{25000, 25999, 26000, 26999} {
		if w := reservedPortWarning(port); w != "" {
			t.Errorf("port %d: unexpected warning %q", port, w)
		}
	}
	for _, port := range []int{0, 851, 24999, 27000, 30000} {
		w := reservedPortWarning(port)
		if w == "" {
			t.Errorf("port %d: want warning, got none", port)
			continue
		}
		if !strings.Contains(w, "26000-26999") {
			t.Errorf("port %d: warning lacks the recommended ranges: %q", port, w)
		}
	}
}

// TestServeRouterDown is the startup no-hang guarantee: with no router
// listening, serve must fail fast with a clear error instead of wedging.
func TestServeRouterDown(t *testing.T) {
	// A port that is definitely closed: listen, note the port, close.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadAddr := ln.Addr().String()
	ln.Close()

	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- serve(deadAddr, testPort, testName, make(chan os.Signal, 1)) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("serve succeeded against a dead router")
		}
		if !strings.Contains(err.Error(), deadAddr) {
			t.Errorf("error %q does not name the router address", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("serve took %v to fail against a dead router (want fast)", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve hung with the router down (want fast failure)")
	}
}

// TestServeLifecycle is the full loop against an in-process router: serve
// registers the port, a client request through the router reaches the
// server (device info proves it), and a signal ends serve cleanly — no
// hang, no leftover goroutine on the conn.
func TestServeLifecycle(t *testing.T) {
	routerNetID, r := startTestRouter(t)

	sigCh := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serve(r.Addr(), testPort, testName, sigCh) }()

	// The port must serve within a few seconds: a device-info read through
	// the router only succeeds once Register bound the port and Serve is
	// answering. If Register had failed, serve would have returned an
	// error immediately.
	var payload []byte
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("serve returned before serving: %v", err)
		default:
		}
		got, err := deviceInfoThroughRouter(r.Addr(), routerNetID, testPort)
		if err == nil {
			payload = got
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never served: last error: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Device-info payload: {Result u32, Version u8, Revision u8, Build u16,
	// Name[16] NUL-padded} — version 1.1.1000, the configured name.
	if len(payload) != 24 {
		t.Fatalf("device info payload = %d bytes, want 24: %x", len(payload), payload)
	}
	if res := binary.LittleEndian.Uint32(payload[0:4]); res != 0 {
		t.Errorf("result = %d, want 0", res)
	}
	if payload[4] != 1 || payload[5] != 1 {
		t.Errorf("version = %d.%d, want 1.1", payload[4], payload[5])
	}
	if build := binary.LittleEndian.Uint16(payload[6:8]); build != 1000 {
		t.Errorf("build = %d, want 1000", build)
	}
	if name := strings.TrimRight(string(payload[8:24]), "\x00"); name != testName {
		t.Errorf("name = %q, want %s", name, testName)
	}

	// SIGINT: serve must close the conn, let Serve return, and exit 0.
	sigCh <- syscall.SIGINT
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve after signal: %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve hung after the signal (want clean shutdown)")
	}
}

// TestServeExitsWhenRouterCloses is the runtime no-hang guarantee: if the
// router dies while the server is serving, the server's conn sees EOF and
// serve exits cleanly (v1 has no reconnect — roadmap S5).
func TestServeExitsWhenRouterCloses(t *testing.T) {
	_, r := startTestRouter(t)

	sigCh := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serve(r.Addr(), testPort, testName, sigCh) }()

	// Wait until the port actually serves, then kill the router under it.
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("serve returned before serving: %v", err)
		default:
		}
		if _, err := deviceInfoThroughRouter(r.Addr(), mustParseNetId(t, testNetIDStr), testPort); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server never served")
		}
		time.Sleep(50 * time.Millisecond)
	}

	_ = r.Close() // closes the server's conn → Serve sees EOF

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve after router close: %v, want nil (clean exit)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve hung after the router closed (want clean exit)")
	}
}

// startTestRouter starts an in-process router on a random localhost port
// with the test NetId and returns its NetId plus the router (cleaned up
// with the test).
func startTestRouter(t *testing.T) (ads.NetId, *router.Router) {
	t.Helper()
	routerNetID, err := ads.ParseNetId(testNetIDStr)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	r := router.NewRouter(routerNetID, "127.0.0.1:0")
	go func() { _ = r.ListenAndServe() }()
	t.Cleanup(func() { _ = r.Close() })

	deadline := time.Now().Add(5 * time.Second)
	for r.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if r.Addr() == "" {
		t.Fatal("router did not start listening")
	}
	return routerNetID, r
}

func mustParseNetId(t *testing.T, s string) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(s)
	if err != nil {
		t.Fatalf("parse netid %q: %v", s, err)
	}
	return id
}

// deviceInfoThroughRouter dials the router, reads the device info of the
// given server port (CmdReadDeviceInfo — the dedicated 0x01 command whose
// response is the 24-byte {Result, Version, Revision, Build, Name[16]}
// payload), and returns that payload. It fails on any transport, header, or
// size problem.
func deviceInfoThroughRouter(routerAddr string, routerNetID ads.NetId, port uint16) ([]byte, error) {
	conn, err := net.Dial("tcp", routerAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return nil, err
	}

	hdr := ads.Header{
		TargetNetId: routerNetID,
		TargetPort:  port,
		SourceNetId: routerNetID,
		CmdId:       ads.CmdReadDeviceInfo,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    0x42,
	}
	if _, err := conn.Write(ads.EncodeFrame(hdr, nil)); err != nil {
		return nil, err
	}
	respHdr, respPayload, err := ads.DecodeFrame(conn)
	if err != nil {
		return nil, err
	}
	if respHdr.ErrorCode != 0 {
		return nil, fmt.Errorf("router error 0x%08X", respHdr.ErrorCode)
	}
	if respHdr.CmdId != ads.CmdReadDeviceInfo || respHdr.InvokeId != hdr.InvokeId ||
		respHdr.StateFlags != ads.StateFlagResponse {
		return nil, fmt.Errorf("unexpected response header: %+v", respHdr)
	}
	if len(respPayload) != 24 {
		return nil, fmt.Errorf("payload = %d bytes, want 24", len(respPayload))
	}
	return respPayload, nil
}
