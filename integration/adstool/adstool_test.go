//go:build cxx

// adstool build + smoke + E2E tests (tag: cxx). The
// binary is built on demand, like the benchmark C++
// client. Run: go test -tags cxx -count=1
// ./integration/adstool/
package integration

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
	// adstoolNetID: router and server share one NetId,
	// same trick as benchmark/main.go.
	adstoolNetID = "192.168.100.10.1.1"
	// adstoolPort is the server's AMS port (851 = PLC runtime).
	adstoolPort = 851
)

// adstoolBin returns the vendored adstool binary path,
// building it on demand (benchmark/cxx pattern).
func adstoolBin(t *testing.T) string {
	t.Helper()
	repo := filepath.Join("..", "..")
	bin := filepath.Join(repo, "build", "adstool", "adstool")
	if _, err := os.Stat(bin); err == nil {
		return bin
	}
	script := filepath.Join(repo, "tools", "build-adstool.sh")
	cmd := exec.Command("bash", script)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build adstool: %v", err)
	}
	return bin
}

// runAdstool runs adstool with a timeout and returns
// stdout, stderr and the error.
func runAdstool(t *testing.T, bin string, args ...string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestAdstoolHelp(t *testing.T) {
	bin := adstoolBin(t)
	out, errs, err := runAdstool(t, bin, "--help")
	if err != nil {
		t.Fatalf("--help: %v\n%s", err, errs)
	}
	for _, want := range []string{"USAGE:", "addroute", "read-symbol"} {
		if !strings.Contains(out, want) {
			t.Errorf("help output missing %q", want)
		}
	}
}

func TestAdstoolVersion(t *testing.T) {
	bin := adstoolBin(t)
	out, errs, err := runAdstool(t, bin, "--version")
	if err != nil {
		t.Fatalf("--version: %v\n%s", err, errs)
	}
	if strings.TrimSpace(out) == "" {
		t.Error("empty version output")
	}
}

// startAdstoolStack runs an in-process router + server
// pair; the server carries MAIN.byByte = 42. The wiring
// mirrors benchmark/main.go's C++ client setup.
func startAdstoolStack(t *testing.T) (gateway, target string) {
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

	s := server.NewServer("AdstoolE2EServer", adstoolPort)
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	if err := s.Register(conn); err != nil {
		_ = conn.Close()
		t.Fatalf("register server: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	if err := s.AddSymbol("MAIN.byByte", ads.BYTE, []byte{42}); err != nil {
		t.Fatalf("add symbol: %v", err)
	}
	return r.Address(), fmt.Sprintf("%s:%d", adstoolNetID, adstoolPort)
}

func TestAdstoolE2E(t *testing.T) {
	gw, target := startAdstoolStack(t)
	bin := adstoolBin(t)

	// state: a registered server runs (RUN == 5).
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw, "state")
	if err != nil {
		t.Fatalf("state: %v\n%s", err, errs)
	}
	if got := strings.TrimSpace(out); got != "5" {
		t.Errorf("state = %q, want 5", got)
	}

	// state --compare: read-only, exit 0 on match.
	_, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"state", "--compare", "5")
	if err != nil {
		t.Errorf("state --compare 5: %v\n%s", err, errs)
	}

	// plc read-symbol prints the value (decimal).
	out, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"plc", "read-symbol", "MAIN.byByte")
	if err != nil {
		t.Fatalf("read-symbol: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "42") {
		t.Errorf("read-symbol = %q, want 42", out)
	}

	// plc write-symbol, then read the new value back.
	_, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"plc", "write-symbol", "MAIN.byByte", "7")
	if err != nil {
		t.Fatalf("write-symbol: %v\n%s", err, errs)
	}
	out, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"plc", "read-symbol", "MAIN.byByte")
	if err != nil {
		t.Fatalf("read-symbol after write: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "7") {
		t.Errorf("read-symbol = %q, want 7", out)
	}

	// plc show-symbols prints JSON with the symbol name.
	out, errs, err = runAdstool(t, bin, target, "--gw="+gw,
		"plc", "show-symbols")
	if err != nil {
		t.Fatalf("show-symbols: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "MAIN.byByte") {
		t.Errorf("show-symbols missing MAIN.byByte:\n%s", out)
	}
}
