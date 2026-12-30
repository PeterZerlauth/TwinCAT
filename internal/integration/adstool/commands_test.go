//go:build cxx

// adstool command-coverage E2E (tag: cxx): drives the
// real Beckhoff tool against the Go stack for the
// commands beyond state/plc/addroute. Run:
// go test -tags cxx -count=1 ./internal/integration/adstool/
package integration

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// startCmdStack runs an in-process router + server pair.
// setup configures the server before it starts serving.
// It returns the gateway address, the netId:port target
// and the server for state assertions.
func startCmdStack(t *testing.T, setup func(*server.Server)) (string, string, *server.Server) {
	t.Helper()
	netID, err := ads.ParseNetId(adstoolNetID)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	s := server.NewServer("AdstoolCmdServer", adstoolPort)
	if setup != nil {
		setup(s)
	}
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	if err := s.Register(conn); err != nil {
		_ = conn.Close()
		t.Fatalf("register server: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return r.Address(), fmt.Sprintf("%s:%d", adstoolNetID, adstoolPort), s
}

// runAdstoolInput is runAdstool with data on stdin, for
// commands that read a payload from the pipe (file write).
func runAdstoolInput(t *testing.T, bin, stdin string, args ...string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Stdin = strings.NewReader(stdin)
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// TestAdstoolNetId: the real tool's discovery (netid)
// reads the router's NetId over UDP service 1.
func TestAdstoolNetId(t *testing.T) {
	bin := adstoolBin(t)
	netID, err := ads.ParseNetId(adstoolNetID)
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	// adstool hard-codes UDP 48899 for discovery.
	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	r.EnableUDP("127.0.0.1:48899")
	if err := r.Start(); err != nil {
		t.Fatalf("router start (is 48899 busy?): %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	out, errs, err := runAdstool(t, bin, "127.0.0.1", "netid")
	if err != nil {
		t.Fatalf("netid: %v\n%s", err, errs)
	}
	if !strings.Contains(out, adstoolNetID) {
		t.Errorf("netid = %q, want it to contain %q", out, adstoolNetID)
	}
}

// TestAdstoolVar: the real tool reads and writes a typed
// symbol through the handle path (HNDBYNAME + VALBYHND).
func TestAdstoolVar(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, func(s *server.Server) {
		// DWORD 42 as a little-endian wire image.
		err := s.AddSymbol("MAIN.dword", symbol.DWORD, []byte{42, 0, 0, 0})
		if err != nil {
			t.Fatalf("add symbol: %v", err)
		}
	})

	// Read: prints the decimal value. --type must precede
	// the positional name (Parse only scans leading args).
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"var", "--type=DWORD", "MAIN.dword")
	if err != nil {
		t.Fatalf("var read: %v\n%s", err, errs)
	}
	if strings.TrimSpace(out) != "42" {
		t.Errorf("var read = %q, want 42", out)
	}

	// Write a new value, then read it back.
	_, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"var", "--type=DWORD", "MAIN.dword", "7")
	if err != nil {
		t.Fatalf("var write: %v\n%s", err, errs)
	}
	out, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"var", "--type=DWORD", "MAIN.dword")
	if err != nil {
		t.Fatalf("var read after write: %v\n%s", err, errs)
	}
	if strings.TrimSpace(out) != "7" {
		t.Errorf("var read after write = %q, want 7", out)
	}
}

// TestAdstoolFile: the real tool writes, reads and
// deletes a file through the server's jailed file service.
func TestAdstoolFile(t *testing.T) {
	bin := adstoolBin(t)
	dir := t.TempDir()
	gw, target, _ := startCmdStack(t, func(s *server.Server) {
		if err := s.SetFileRoot(dir); err != nil {
			t.Fatalf("set file root: %v", err)
		}
	})

	// Write a file from stdin.
	const content = "hello from adstool\n"
	_, errs, err := runAdstoolInput(t, bin, content,
		target, "--gw="+gw, "file", "write", "/note.txt")
	if err != nil {
		t.Fatalf("file write: %v\n%s", err, errs)
	}

	// Read it back; the bytes must match exactly.
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"file", "read", "/note.txt")
	if err != nil {
		t.Fatalf("file read: %v\n%s", err, errs)
	}
	if out != content {
		t.Errorf("file read = %q, want %q", out, content)
	}

	// Delete it; a later read must then fail.
	_, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"file", "delete", "/note.txt")
	if err != nil {
		t.Fatalf("file delete: %v\n%s", err, errs)
	}
	_, _, err = runAdstool(t, bin, target, "--gw="+gw,
		"file", "read", "/note.txt")
	if err == nil {
		t.Error("file read after delete: want error, got nil")
	}
}

// TestAdstoolSysServReconfig: the real tool triggers a
// device RECONFIG; the server restarts into CONFIG.
func TestAdstoolSysServReconfig(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, s := startCmdStack(t, nil)

	_, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"sysserv", "reconfig")
	if err != nil {
		t.Fatalf("sysserv reconfig: %v\n%s", err, errs)
	}
	if got := s.State().AdsState; got != ads.StateConfig {
		t.Errorf("state after reconfig = %d, want CONFIG (%d)",
			got, ads.StateConfig)
	}
}

// TestAdstoolRaw: the real tool reads a raw index group
// (240 = AdsSysServState) and prints the raw bytes.
func TestAdstoolRaw(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	// --read must precede the positionals (Parse only
	// scans leading args); group 240 = AdsSysServState.
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"raw", "--read=16", "240", "0")
	if err != nil {
		t.Fatalf("raw read: %v\n%s", err, errs)
	}
	if len(out) != 16 {
		t.Fatalf("raw read returned %d bytes, want 16", len(out))
	}
	// First u16 is the ADS state; a registered server runs.
	if out[0] != byte(ads.StateRun) {
		t.Errorf("raw state byte = %d, want RUN (%d)",
			out[0], ads.StateRun)
	}
}
