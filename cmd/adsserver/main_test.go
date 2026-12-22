// Tests for the adsserver CLI: port validation, the reserved-port warning,
// the exit-error mapping, the sample symbol table, and the full serve
// lifecycle — registration against an in-process router, readable sample
// symbols, and clean signal-driven shutdown.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

func TestRunPortValidation(t *testing.T) {
	// Invalid ports fail before any signal wiring or dial.
	for _, port := range []int{-1, 0, 65536, 70000} {
		err := run(port, "X")
		if err == nil || !strings.Contains(err.Error(), "port out of range") {
			t.Errorf("run(%d) = %v, want a port-out-of-range error", port, err)
		}
	}
}

func TestReservedPortWarning(t *testing.T) {
	for _, tc := range []struct {
		port     int
		wantWarn bool
	}{
		{25000, false}, // CUSTOMER, low edge
		{26000, false}, // CUSTOMERPRIVATE, the default
		{26999, false}, // CUSTOMERPRIVATE, high edge
		{1, true},
		{851, true},
		{24999, true},
		{27000, true},
		{65535, true},
	} {
		got := reservedPortWarning(tc.port)
		if (got != "") != tc.wantWarn {
			t.Errorf("reservedPortWarning(%d) = %q, want warning %v", tc.port, got, tc.wantWarn)
		}
	}
}

func TestServeDone(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      error
		wantErr string // "" = expect nil (clean exit)
	}{
		{"nil", nil, ""},
		{"eof", io.EOF, ""},
		{"conn closed", net.ErrClosed, ""},
		{"wrapped eof", fmt.Errorf("serve: %w", io.EOF), ""},
		{"other", errors.New("boom"), "serve: boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := serveDone(tc.in)
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("serveDone(%v) = %v, want nil", tc.in, err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("serveDone(%v) = %v, want %q", tc.in, err, tc.wantErr)
			}
		})
	}
}

func TestAddSampleSymbols(t *testing.T) {
	s := server.NewServer("TEST", 26000)
	if err := addSampleSymbols(s); err != nil {
		t.Fatalf("addSampleSymbols: %v", err)
	}
	if got := s.Table().Len(); got != 8 {
		t.Errorf("table Len = %d, want 8", got)
	}
	for _, tc := range []struct {
		name     string
		dataType uint32
		value    []byte
	}{
		{"MAIN.byByte", ads.DTByte, []byte{42}},
		{"MAIN.byWord", ads.DTWord, []byte{0x02, 0x01}},
		{"MAIN.dwDWord", ads.DTDWord, []byte{0xE8, 0x03, 0x00, 0x00}},
		{"MAIN.iInt", ads.DTInt, []byte{0xF9, 0xFF}},
		{"MAIN.rReal", ads.DTReal, []byte{0x00, 0x00, 0x60, 0x40}},
		{"MAIN.bBool", ads.DTBool, []byte{1}},
		{"MAIN.sGreeting", ads.DTString, []byte("hello\x00\x00\x00\x00\x00\x00")},
		{"MAIN.wName", ads.DTWString, []byte{0x68, 0x00, 0x69, 0x00, 0, 0, 0, 0, 0, 0}},
	} {
		sym, err := s.Table().Get(tc.name)
		if err != nil {
			t.Fatalf("Get %s: %v", tc.name, err)
		}
		if sym.DataType != tc.dataType || !bytes.Equal(sym.Value, tc.value) {
			t.Errorf("%s = type 0x%02X value % X, want type 0x%02X value % X",
				tc.name, sym.DataType, sym.Value, tc.dataType, tc.value)
		}
		if !sym.Writable {
			t.Errorf("%s: demo table symbols must be writable", tc.name)
		}
	}

	// A second seeding run collides with the existing names.
	if err := addSampleSymbols(s); err == nil {
		t.Error("addSampleSymbols on a seeded server = nil, want a duplicate-name error")
	}
}

// TestServeLifecycle runs the real serve against an in-process router on an
// ephemeral port: the server registers, its sample table becomes readable
// through the router, and a signal ends serve cleanly (exit 0) with the
// serve goroutine joined.
func TestServeLifecycle(t *testing.T) {
	netID, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router Start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	const port = 26000 // an AMS port on this router, not a TCP port
	sigCh := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serve(r.Address(), port, "LIFECYCLE", sigCh) }()

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect("192.168.100.10.1.1", port); err != nil {
		t.Fatalf("client Connect: %v", err)
	}

	// The registration exchange is async: poll until the sample table is
	// readable through the router.
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, rerr := c.Read("MAIN.byByte")
		if rerr == nil && v == uint8(42) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sample symbol not readable in time: %v", rerr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A signal must end serve cleanly, after the serve goroutine returned.
	// First the string sample: the typed Read decodes the whole NUL-terminated
	// buffer back to the Go string (registration is atomic per table, so once
	// byByte is readable the strings are too).
	v, rerr := c.Read("MAIN.sGreeting")
	if rerr != nil {
		t.Fatalf("Read MAIN.sGreeting: %v", rerr)
	}
	if v != "hello" {
		t.Errorf("MAIN.sGreeting = %v, want %q", v, "hello")
	}

	sigCh <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve after signal = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after signal")
	}
}
