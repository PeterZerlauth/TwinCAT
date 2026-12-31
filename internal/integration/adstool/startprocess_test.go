//go:build cxx

// adstool startprocess E2E (tag: cxx): the real tool
// spawns a process on the server via SYSTEMSERVICE_-
// STARTPROCESS (index group 500). Run:
// go test -tags cxx -count=1 ./internal/integration/adstool/
package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/server"
)

// TestAdstoolStartProcess: the real tool spawns a child
// process on the server. The server runs it via exec; we
// prove it ran by polling for the file touch creates.
func TestAdstoolStartProcess(t *testing.T) {
	touch, err := exec.LookPath("touch")
	if err != nil {
		t.Skip("touch not available:", err)
	}
	marker := filepath.Join(t.TempDir(), "spawned")
	gw, target, _ := startCmdStack(t, func(s *server.Server) {
		s.SetProcessSpawning(true)
	})
	bin := adstoolBin(t)

	// startprocess <application> <commandline>: application
	// is the absolute path to touch, commandline the marker.
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"startprocess", touch, marker)
	if err != nil {
		t.Fatalf("startprocess: %v\nstdout: %s\nstderr: %s", err, out, errs)
	}

	// The server starts the child asynchronously; poll for
	// the marker file touch creates.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return // the process ran
		}
		if time.Now().After(deadline) {
			t.Fatalf("marker %s never created; process not spawned", marker)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestAdstoolStartProcessDisabled: with process spawning
// off, the server refuses (ErrServiceNotSupported) and
// adstool exits non-zero.
func TestAdstoolStartProcessDisabled(t *testing.T) {
	touch, err := exec.LookPath("touch")
	if err != nil {
		t.Skip("touch not available:", err)
	}
	gw, target, _ := startCmdStack(t, nil) // spawning disabled
	bin := adstoolBin(t)

	_, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"startprocess", touch, filepath.Join(t.TempDir(), "x"))
	if err == nil {
		t.Errorf("startprocess with spawning disabled: want error, got nil\nstderr: %s", errs)
	}
}
