//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCtrlCStopsRouter: SIGINT shuts the router down
// cleanly and reports that it stopped.
func TestCtrlCStopsRouter(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not available")
	}
	bin := filepath.Join(t.TempDir(), "router-sigint")
	if out, err := exec.Command(goTool, "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}

	// Unique ports keep this test clear of the fixed
	// 48898/48899 other tests in the suite use.
	cfg := filepath.Join(t.TempDir(), "config.json")
	content := `{"AmsRouter":{"TcpPort":48997,"UdpPort":48998}}`
	if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "-config", cfg, "-log", "0")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	chunks := make(chan string, 64)
	go func() {
		buf := make([]byte, 128)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				chunks <- string(buf[:n])
			}
			if err != nil {
				close(chunks)
				return
			}
		}
	}()

	var out strings.Builder
	for !strings.Contains(out.String(), "Press Ctrl+C") {
		select {
		case s, ok := <-chunks:
			if !ok {
				t.Fatalf("router exited before the banner: %s", out.String())
			}
			out.WriteString(s)
		case <-time.After(10 * time.Second):
			t.Fatal("router never printed its banner")
		}
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	// If shutdown hangs, kill so the test cannot wedge.
	kill := time.AfterFunc(10*time.Second, func() {
		_ = cmd.Process.Kill()
	})
	for s := range chunks {
		out.WriteString(s)
	}
	kill.Stop()

	if err := cmd.Wait(); err != nil {
		t.Fatalf("router exit = %v, want a clean exit", err)
	}
	if !strings.Contains(out.String(), "router stopped") {
		t.Fatalf("output lacks the stop report: %q", out.String())
	}
}
