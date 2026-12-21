package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
	"github.com/PeterZerlauth/Beckhoff/router"
)

const (
	testNetIDStr = "192.168.100.10.1.1"
	testPort     = 26000 // CUSTOMERPRIVATE range (roadmap S6 guidance)
)

// writeConfig writes a server config JSON file to a temp dir and returns its
// path.
func writeConfig(t *testing.T, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return p
}

func TestLoadConfig(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		p := writeConfig(t, `{
		  "AmsServer": {
		    "Name": "TestAdsServer1",
		    "Port": 26000,
		    "Router": { "Address": "127.0.0.1", "NetId": "192.168.100.10.1.1" }
		  }
		}`)
		cfg, err := loadConfig(p)
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.AmsServer.Name != "TestAdsServer1" || cfg.AmsServer.Port != testPort {
			t.Errorf("cfg = %+v", cfg.AmsServer)
		}
		// Router.Port defaults to the AMS router port (48898).
		if cfg.AmsServer.Router.Port != ads.RouterPort {
			t.Errorf("Router.Port = %d, want %d", cfg.AmsServer.Router.Port, ads.RouterPort)
		}
		if got := cfg.routerAddr(); got != "127.0.0.1:48898" {
			t.Errorf("routerAddr = %q", got)
		}
	})

	bad := map[string]string{
		"missing name":         `{"AmsServer":{"Port":26000,"Router":{"Address":"127.0.0.1","NetId":"192.168.100.10.1.1"}}}`,
		"missing port":         `{"AmsServer":{"Name":"X","Router":{"Address":"127.0.0.1","NetId":"192.168.100.10.1.1"}}}`,
		"port zero":            `{"AmsServer":{"Name":"X","Port":0,"Router":{"Address":"127.0.0.1","NetId":"192.168.100.10.1.1"}}}`,
		"port overflow":        `{"AmsServer":{"Name":"X","Port":70000,"Router":{"Address":"127.0.0.1","NetId":"192.168.100.10.1.1"}}}`,
		"missing addr":         `{"AmsServer":{"Name":"X","Port":26000,"Router":{"NetId":"192.168.100.10.1.1"}}}`,
		"missing netid":        `{"AmsServer":{"Name":"X","Port":26000,"Router":{"Address":"127.0.0.1"}}}`,
		"bad netid":            `{"AmsServer":{"Name":"X","Port":26000,"Router":{"Address":"127.0.0.1","NetId":"192.168.1"}}}`,
		"router port overflow": `{"AmsServer":{"Name":"X","Port":26000,"Router":{"Address":"127.0.0.1","NetId":"192.168.100.10.1.1","Port":70000}}}`,
		"not json":             `{{{`,
	}
	for name, data := range bad {
		t.Run("invalid: "+name, func(t *testing.T) {
			if _, err := loadConfig(writeConfig(t, data)); err == nil {
				t.Error("loadConfig succeeded, want error")
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		if _, err := loadConfig(filepath.Join(t.TempDir(), "nope.json")); err == nil {
			t.Error("loadConfig succeeded, want error")
		}
	})
}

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

	host, portStr, err := net.SplitHostPort(deadAddr)
	if err != nil {
		t.Fatalf("split %q: %v", deadAddr, err)
	}
	routerPort := 0
	fmt.Sscanf(portStr, "%d", &routerPort)

	cfg := &ServerConfig{}
	cfg.AmsServer.Name = "TestAdsServer1"
	cfg.AmsServer.Port = testPort
	cfg.AmsServer.Router.Address = host
	cfg.AmsServer.Router.Port = routerPort
	cfg.AmsServer.Router.NetId = testNetIDStr

	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- serve(cfg, make(chan os.Signal, 1)) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("serve succeeded against a dead router")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("serve took %v to fail against a dead router (want fast)", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve hung with the router down (want fast failure)")
	}
}

// TestServeLifecycle is the full loop against an in-process router: serve
// registers port 26000, a client request through the router reaches the
// server (device info proves it), and a signal ends serve cleanly — no hang,
// no leftover goroutine on the conn.
func TestServeLifecycle(t *testing.T) {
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

	host, portStr, err := net.SplitHostPort(r.Addr())
	if err != nil {
		t.Fatalf("split router addr %q: %v", r.Addr(), err)
	}
	routerPort := 0
	fmt.Sscanf(portStr, "%d", &routerPort)

	p := writeConfig(t, fmt.Sprintf(`{
	  "AmsServer": {
	    "Name": "TestAdsServer1",
	    "Port": %d,
	    "Router": { "Address": %q, "Port": %d, "NetId": %q }
	  }
	}`, testPort, host, routerPort, testNetIDStr))
	cfg, err := loadConfig(p)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serve(cfg, sigCh) }()

	// The port must serve within a few seconds: a device-info read through
	// the router only succeeds once Register bound the port and Serve is
	// answering. If Register had failed, serve would have returned an
	// error immediately.
	var payload []byte
	deadline = time.Now().Add(5 * time.Second)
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
	if name := strings.TrimRight(string(payload[8:24]), "\x00"); name != "TestAdsServer1" {
		t.Errorf("name = %q, want TestAdsServer1", name)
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

	host, portStr, err := net.SplitHostPort(r.Addr())
	if err != nil {
		t.Fatalf("split router addr %q: %v", r.Addr(), err)
	}
	routerPort := 0
	fmt.Sscanf(portStr, "%d", &routerPort)

	p := writeConfig(t, fmt.Sprintf(`{
	  "AmsServer": {
	    "Name": "TestAdsServer1",
	    "Port": %d,
	    "Router": { "Address": %q, "Port": %d, "NetId": %q }
	  }
	}`, testPort, host, routerPort, testNetIDStr))
	cfg, err := loadConfig(p)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serve(cfg, sigCh) }()

	// Wait until the port actually serves, then kill the router under it.
	deadline = time.Now().Add(5 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("serve returned before serving: %v", err)
		default:
		}
		if _, err := deviceInfoThroughRouter(r.Addr(), routerNetID, testPort); err == nil {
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
