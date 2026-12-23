// Tests for the adsserver CLI: port validation, the reserved-port warning,
// the exit-error mapping, the sample symbol table, and the full serve
// lifecycle — registration against an in-process router, readable sample
// symbols, and clean signal-driven shutdown.
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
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
		err := run(port, "X", "", false)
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

// TestServeFileDir runs serve with a file root: the file service answers
// through the router (FOPEN write, FWRITE, FCLOSE, FOPEN read, FREAD) and
// the bytes land in the host directory.
func TestServeFileDir(t *testing.T) {
	netID, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router Start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	root := t.TempDir()
	const port = 26001
	sigCh := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serve(r.Address(), port, "FILEDIR", root, false, sigCh) }()

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect("192.168.100.10.1.1", port); err != nil {
		t.Fatalf("client Connect: %v", err)
	}

	// Poll until the server is registered and serving.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := c.ReadWrite(ads.IGrpSysServFOpen,
			uint32(ads.FOpenRead), 4, []byte("/probe.txt")); err != nil {
			// ErrDeviceNotFound (missing file) means the service is up;
			// anything else (registration race) keeps polling.
			var aerr *ads.Error
			if errors.As(err, &aerr) && aerr.Code == ads.ErrDeviceNotFound.Code {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("file service not up in time: %v", err)
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		break // unexpected success: treat as up
	}

	// Write a file through the service.
	h, err := c.ReadWrite(ads.IGrpSysServFOpen,
		uint32(ads.FOpenWrite|ads.FOpenEnsureDir), 4, []byte("/sub/hello.txt"))
	if err != nil {
		t.Fatalf("FOPEN write: %v", err)
	}
	handle := binary.LittleEndian.Uint32(h)
	if _, err := c.ReadWrite(ads.IGrpSysServFWrite, handle, 0, []byte("via filedir")); err != nil {
		t.Fatalf("FWRITE: %v", err)
	}
	if _, err := c.ReadWrite(ads.IGrpSysServFClose, handle, 0, nil); err != nil {
		t.Fatalf("FCLOSE: %v", err)
	}

	// Read it back and check the host directory.
	h, err = c.ReadWrite(ads.IGrpSysServFOpen, uint32(ads.FOpenRead), 4, []byte("/sub/hello.txt"))
	if err != nil {
		t.Fatalf("FOPEN read: %v", err)
	}
	handle = binary.LittleEndian.Uint32(h)
	data, err := c.ReadWrite(ads.IGrpSysServFRead, handle, 4096, nil)
	if err != nil {
		t.Fatalf("FREAD: %v", err)
	}
	if string(data) != "via filedir" {
		t.Errorf("FREAD = %q, want %q", data, "via filedir")
	}
	_, err = c.ReadWrite(ads.IGrpSysServFClose, handle, 0, nil)
	if err != nil {
		t.Fatalf("FCLOSE: %v", err)
	}
	onDisk, err := os.ReadFile(filepath.Join(root, "sub", "hello.txt"))
	if err != nil || string(onDisk) != "via filedir" {
		t.Errorf("host file = %q, %v", onDisk, err)
	}

	sigCh <- syscall.SIGTERM
	if err := <-done; err != nil {
		t.Errorf("serve after signal = %v, want nil", err)
	}
}

// TestServeBadFileDir fails fast when the file root does not exist: serve
// returns the SetFileRoot error before any registration happens.
func TestServeBadFileDir(t *testing.T) {
	netID, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router Start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	sigCh := make(chan os.Signal, 1)
	err = serve(r.Address(), 26002, "BADFILEDIR", filepath.Join(t.TempDir(), "missing"), false, sigCh)
	if err == nil || !strings.Contains(err.Error(), "SetFileRoot") {
		t.Errorf("serve with missing file root = %v, want a SetFileRoot error", err)
	}
}

// TestServeEnableProc runs serve with process spawning enabled: the client
// starts /bin/sh through the router (plain and hidden) and the spawned
// processes touch marker files in the host directory.
func TestServeEnableProc(t *testing.T) {
	netID, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router Start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	dir := t.TempDir()
	const port = 26003
	sigCh := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serve(r.Address(), port, "PROCS", "", true, sigCh) }()

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect("192.168.100.10.1.1", port); err != nil {
		t.Fatalf("client Connect: %v", err)
	}

	// Poll until the server is registered and serving: SETNUMPROC is
	// ungated, so its success means the server answers.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := c.SetNumProc(4); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server not up in time: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	spawn := func(name string, hidden bool) string {
		marker := filepath.Join(dir, name)
		if err := c.StartProcess("/bin/sh", dir, `-c "touch `+marker+`"`, hidden); err != nil {
			t.Fatalf("StartProcess(%s): %v", name, err)
		}
		return marker
	}
	waitFor := func(path string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(path); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("spawned process never created %s", path)
	}

	waitFor(spawn("spawned", false))
	waitFor(spawn("hidden-spawned", true))

	sigCh <- syscall.SIGTERM
	if err := <-done; err != nil {
		t.Errorf("serve after signal = %v, want nil", err)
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
	go func() { done <- serve(r.Address(), port, "LIFECYCLE", "", false, sigCh) }()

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
