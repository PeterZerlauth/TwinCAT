// Tests for the adsclient CLI: state/value parsing and formatting, command
// dispatch (fail-fast before any dial), and — over a real in-process router
// on the conventional 127.0.0.1:48898 plus a registered server — the full
// mainRun path every subcommand takes. The router runs under a non-loopback
// NetId; the CLI learns it from the router instead of hardcoding one.
package main

import (
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

// testServerPort is the AMS port the test server registers (outside the
// router-allocated client pool, like the demo server in cmd/adsserver).
const testServerPort = 26000

func TestParseState(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    uint16
		wantErr string // substring; "" = expect success
	}{
		{"0", 0, ""},
		{"5", 5, ""},
		{"19", 19, ""},
		{"abc", 0, `parse ADS state "abc"`},
		{"-1", 0, `parse ADS state "-1"`},
		{"20", 0, "out of range"},
		{"65536", 0, `parse ADS state "65536"`},
	} {
		got, err := parseState("ADS", tc.in)
		if tc.wantErr == "" {
			if err != nil || got != tc.want {
				t.Errorf("parseState(%q) = %d, %v; want %d, nil", tc.in, got, err, tc.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("parseState(%q) = %d, nil; want error containing %q", tc.in, got, tc.wantErr)
		} else if !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("parseState(%q) error = %q; want containing %q", tc.in, err, tc.wantErr)
		}
	}
}

func TestParseValue(t *testing.T) {
	for _, tc := range []struct {
		dt      uint32
		in      string
		want    any
		wantErr bool
	}{
		{ads.DTBool, "true", true, false},
		{ads.DTBool, "0", false, false},
		{ads.DTBool, "maybe", nil, true},
		{ads.DTSInt, "-128", int8(-128), false},
		{ads.DTSInt, "128", nil, true},
		{ads.DTInt, "-7", int16(-7), false},
		{ads.DTDInt, "42", int32(42), false},
		{ads.DTLInt, "12345", int64(12345), false},
		{ads.DTByte, "255", uint8(255), false},
		{ads.DTByte, "256", nil, true},
		{ads.DTWord, "258", uint16(258), false},
		{ads.DTDWord, "1000", uint32(1000), false},
		{ads.DTLWord, "18446744073709551615", ^uint64(0), false},
		{ads.DTReal, "3.5", float32(3.5), false},
		{ads.DTLReal, "2.75", float64(2.75), false},
		// BIGTYPE: hex bytes, any separators (or none), 0x prefix
		// optional; at least one byte required.
		{ads.DTBigType, "01 02 ff", []byte{0x01, 0x02, 0xFF}, false},
		{ads.DTBigType, "0x01,0x02,0xff", []byte{0x01, 0x02, 0xFF}, false},
		{ads.DTBigType, "deadbeef", []byte{0xDE, 0xAD, 0xBE, 0xEF}, false},
		{ads.DTBigType, "ff", []byte{0xFF}, false},
		{ads.DTBigType, "", nil, true},
		{ads.DTBigType, "xyz", nil, true},
		{ads.DTBigType, "01 0", nil, true},
		{ads.DTBigType, "0x", nil, true},
		// PLC strings pass through as Go strings; Write encodes them
		// into the symbol's NUL-terminated buffer (size checked there).
		// VOID is not writable: rejected up front.
		{ads.DTString, "hello", "hello", false},
		{ads.DTWString, "héllo", "héllo", false},
		{ads.DTVoid, "x", nil, true},
	} {
		got, err := parseValue(tc.dt, tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseValue(0x%02X, %q) = %v, nil; want error", tc.dt, tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseValue(0x%02X, %q): %v", tc.dt, tc.in, err)
			continue
		}
		// DeepEqual: BIGTYPE values are []byte (uncomparable with ==).
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseValue(0x%02X, %q) = %v (%T), want %v (%T)",
				tc.dt, tc.in, got, got, tc.want, tc.want)
		}
	}
}

func TestFormatValue(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{true, "true"},
		{false, "false"},
		{int8(-7), "-7"},
		{int16(-7), "-7"},
		{int32(-7), "-7"},
		{int64(-7), "-7"},
		{uint8(42), "42"},
		{uint16(258), "258"},
		{uint32(1000), "1000"},
		{uint64(1) << 63, "9223372036854775808"},
		{float32(3.5), "3.5"},
		{float64(2.75), "2.75"},
		{"raw", "raw"},
		// BIGTYPE: the raw memory image prints as hex.
		{[]byte{0x01, 0x02, 0xFF}, "0102ff"},
		{[]byte{}, ""},
	} {
		if got := formatValue(tc.in); got != tc.want {
			t.Errorf("formatValue(%v (%T)) = %q, want %q", tc.in, tc.in, got, tc.want)
		}
	}
}

func TestResolveCommand(t *testing.T) {
	// Unknown commands and wrong argument counts fail before any dial.
	for _, tc := range []struct {
		cmd     string
		args    []string
		wantErr string
	}{
		{"frobnicate", nil, `unknown command "frobnicate"`},
		{"read", nil, "read takes exactly one symbol name"},
		{"read", []string{"a", "b"}, "read takes exactly one symbol name"},
		{"write", []string{"a"}, "write takes a symbol name and a value"},
		{"info", nil, "info takes exactly one symbol name"},
		{"list", []string{"x"}, "list takes no arguments"},
		{"datatypes", []string{"x"}, "datatypes takes no arguments"},
		{"state", []string{"x"}, "state takes no arguments"},
		{"setstate", []string{"5"}, "setstate takes an ADS state and a device state"},
		{"setstate", []string{"abc", "0"}, `parse ADS state "abc"`},
		{"setstate", []string{"5", "abc"}, `parse device state "abc"`},
		{"setstate", []string{"20", "0"}, "ADS state 20 out of range"},
		{"setstate", []string{"0", "20"}, "device state 20 out of range"},
		{"deviceinfo", []string{"x"}, "deviceinfo takes no arguments"},
	} {
		fn, err := resolveCommand(tc.cmd, tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("resolveCommand(%q, %v) error = %v, want containing %q",
				tc.cmd, tc.args, err, tc.wantErr)
		}
		if fn != nil {
			t.Errorf("resolveCommand(%q, %v) returned a function with an error", tc.cmd, tc.args)
		}
	}
	// Valid invocations return a runnable function.
	for _, tc := range []struct {
		cmd  string
		args []string
	}{
		{"read", []string{"MAIN.x"}},
		{"write", []string{"MAIN.x", "1"}},
		{"info", []string{"MAIN.x"}},
		{"list", nil},
		{"state", nil},
		{"setstate", []string{"5", "0"}},
		{"deviceinfo", nil},
	} {
		fn, err := resolveCommand(tc.cmd, tc.args)
		if err != nil || fn == nil {
			t.Errorf("resolveCommand(%q, %v) = (fn present: %v), %v; want a function and nil error",
				tc.cmd, tc.args, fn != nil, err)
		}
	}
}

func TestMainRunValidatesBeforeDial(t *testing.T) {
	// No router runs for these cases: the errors must come from command-line
	// validation, not from a failed dial — a dial error would say "dial
	// router" and a bind error "connect target" instead of the validation
	// message below.
	for _, tc := range []struct {
		name    string
		port    int
		cmd     string
		args    []string
		wantErr string
	}{
		{"high port", 99999, "list", nil, "port out of range: 99999"},
		{"zero port", 0, "read", []string{"MAIN.x"}, "port out of range: 0"},
		{"unknown command", defaultPort, "frobnicate", nil, `unknown command "frobnicate"`},
		{"missing argument", defaultPort, "read", nil, "read takes exactly one symbol name"},
		{"bad setstate", defaultPort, "setstate", []string{"x", "0"}, `parse ADS state "x"`},
		{"setstate out of range", defaultPort, "setstate", []string{"20", "0"}, "out of range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := captureStdout(t, func() error {
				return mainRun(tc.port, tc.cmd, tc.args)
			})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("mainRun(%d, %q, %v) error = %v, want containing %q",
					tc.port, tc.cmd, tc.args, err, tc.wantErr)
			}
		})
	}
}

// startTestStack runs a real router on the conventional 127.0.0.1:48898
// (what client.NewClient dials) under a non-loopback NetId — the CLI learns
// it from the router, exactly like on a real machine — plus a real server
// with a small sample table registered on it, and waits until a symbol is
// readable through the router. Tests skip when the port is taken — the
// convention client/api_test.go uses for the conventional address.
func startTestStack(t *testing.T) {
	t.Helper()
	netID, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:48898")
	if err := r.Start(); err != nil {
		t.Skipf("router on 127.0.0.1:48898 not available: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	s := server.NewServer("TESTSERVER", testServerPort)
	symbols := []struct {
		name string
		dt   uint32
		val  []byte
	}{
		{"MAIN.byByte", ads.DTByte, []byte{42}},
		{"MAIN.iInt", ads.DTInt, []byte{0xF9, 0xFF}},               // -7
		{"MAIN.rReal", ads.DTReal, []byte{0x00, 0x00, 0x60, 0x40}}, // 3.5
		{"MAIN.bBool", ads.DTBool, []byte{1}},                      // true
		{"MAIN.roConst", ads.DTWord, []byte{0x02, 0x01}},           // read-only
	}
	for _, sym := range symbols {
		var err error
		if sym.name == "MAIN.roConst" {
			err = s.AddReadOnlySymbol(sym.name, sym.dt, sym.val)
		} else {
			err = s.AddSymbol(sym.name, sym.dt, sym.val)
		}
		if err != nil {
			t.Fatalf("add symbol %s: %v", sym.name, err)
		}
	}
	go func() { _ = s.StartWithRouter("127.0.0.1:48898") }()

	// The registration exchange is async: poll until the sample table is
	// readable through the router.
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, derr := client.Dial(r.Address())
		if derr == nil {
			cerr := c.Connect(netID.String(), testServerPort)
			v, rerr := c.Read("MAIN.byByte")
			_ = c.Close()
			if cerr == nil && rerr == nil && v == uint8(42) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("test server did not become readable in time: %v", derr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMainRunEndToEnd(t *testing.T) {
	startTestStack(t)

	t.Run("read byte", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "read", []string{"MAIN.byByte"})
		})
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if out != "42\n" {
			t.Errorf("output = %q, want %q", out, "42\n")
		}
	})

	t.Run("read float and bool", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "read", []string{"MAIN.rReal"})
		})
		if err != nil || out != "3.5\n" {
			t.Errorf("read MAIN.rReal = %q, %v; want %q, nil", out, err, "3.5\n")
		}
		out, err = captureStdout(t, func() error {
			return mainRun(testServerPort, "read", []string{"MAIN.bBool"})
		})
		if err != nil || out != "true\n" {
			t.Errorf("read MAIN.bBool = %q, %v; want %q, nil", out, err, "true\n")
		}
	})

	t.Run("read unknown symbol", func(t *testing.T) {
		_, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "read", []string{"MAIN.nope"})
		})
		if !errors.Is(err, ads.ErrSymbolNotFound) {
			t.Errorf("read MAIN.nope error = %v, want ErrSymbolNotFound", err)
		}
	})

	t.Run("write then read", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "write", []string{"MAIN.iInt", "5"})
		})
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		if out != "wrote 5 to MAIN.iInt\n" {
			t.Errorf("write output = %q", out)
		}
		out, err = captureStdout(t, func() error {
			return mainRun(testServerPort, "read", []string{"MAIN.iInt"})
		})
		if err != nil || out != "5\n" {
			t.Errorf("read after write = %q, %v; want %q, nil", out, err, "5\n")
		}
	})

	t.Run("write bad value", func(t *testing.T) {
		_, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "write", []string{"MAIN.iInt", "abc"})
		})
		if err == nil || !strings.Contains(err.Error(), `parse "abc" as INT`) {
			t.Errorf("write abc error = %v, want parse-as-INT error", err)
		}
	})

	t.Run("write read-only symbol", func(t *testing.T) {
		_, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "write", []string{"MAIN.roConst", "1"})
		})
		if !errors.Is(err, ads.ErrAccessDenied) {
			t.Errorf("write read-only error = %v, want ErrAccessDenied", err)
		}
	})

	t.Run("info", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "info", []string{"MAIN.byByte"})
		})
		if err != nil {
			t.Fatalf("info: %v", err)
		}
		for _, want := range []string{"name:   MAIN.byByte", "handle: ", "type:   BYTE", "size:   1"} {
			if !strings.Contains(out, want) {
				t.Errorf("info output %q lacks %q", out, want)
			}
		}
	})

	t.Run("list", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "list", nil)
		})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		for _, want := range []string{"MAIN.byByte", "MAIN.iInt", "MAIN.rReal", "MAIN.bBool", "MAIN.roConst",
			"BYTE", "INT", "REAL", "BOOL", "WORD"} {
			if !strings.Contains(out, want) {
				t.Errorf("list output lacks %q", want)
			}
		}
	})

	t.Run("state", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "state", nil)
		})
		if err != nil {
			t.Fatalf("state: %v", err)
		}
		// Registered servers leave CONFIG and report RUN (5).
		if !strings.Contains(out, "ADS state:    5") || !strings.Contains(out, "Device state: ") {
			t.Errorf("state output = %q, want ADS state 5", out)
		}
	})

	t.Run("setstate", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "setstate", []string{"6", "0"})
		})
		if err != nil {
			t.Fatalf("setstate: %v", err)
		}
		if out != "state set to 6/0\n" {
			t.Errorf("setstate output = %q", out)
		}
		out, err = captureStdout(t, func() error {
			return mainRun(testServerPort, "state", nil)
		})
		if err != nil || !strings.Contains(out, "ADS state:    6") {
			t.Errorf("state after setstate = %q, %v; want ADS state 6", out, err)
		}
	})

	t.Run("deviceinfo", func(t *testing.T) {
		out, err := captureStdout(t, func() error {
			return mainRun(testServerPort, "deviceinfo", nil)
		})
		if err != nil {
			t.Fatalf("deviceinfo: %v", err)
		}
		for _, want := range []string{"device:  TESTSERVER", "version: ", "build: "} {
			if !strings.Contains(out, want) {
				t.Errorf("deviceinfo output %q lacks %q", out, want)
			}
		}
	})
}

// captureStdout runs fn with os.Stdout redirected into a pipe and returns
// everything fn printed together with fn's error. The reader goroutine
// drains the pipe concurrently, so output larger than the pipe buffer
// cannot deadlock fn.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	orig := os.Stdout
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = pw
	out := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(pr)
		out <- string(b)
	}()
	runErr := fn()
	pw.Close()
	os.Stdout = orig
	return <-out, runErr
}
