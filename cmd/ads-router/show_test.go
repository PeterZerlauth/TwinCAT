package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPrintConfigShowFile: an existing config prints a
// path header followed by the file contents verbatim.
func TestPrintConfigShowFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := "{\"AmsRouter\":{\"Name\":\"ShowTest\"}}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := printConfigShow(&b, path); err != nil {
		t.Fatal(err)
	}
	want := "ads-router: config " + path + "\n" + body
	if got := b.String(); got != want {
		t.Errorf("printConfigShow =\n%s\nwant\n%s", got, want)
	}
}

// TestPrintConfigShowFileNoTrailingNewline: a config
// without a final newline still ends with one.
func TestPrintConfigShowFileNoTrailingNewline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := printConfigShow(&b, path); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.HasSuffix(got, "{}\n") {
		t.Errorf("printConfigShow = %q, want trailing newline", got)
	}
}

// TestPrintConfigShowMissing: a missing config prints the
// zero-config note followed by the annotated schema.
func TestPrintConfigShowMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope.json")
	var b strings.Builder
	if err := printConfigShow(&b, path); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, want := range []string{
		"no config file at " + path,
		"zero-config defaults apply",
		"Configuration file (JSON):",
		"RemoteConnections",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("-show fallback missing %q", want)
		}
	}
}

// TestPrintConfigShowDirectory: a directory path fails
// with a real error (not the missing-file fallback).
func TestPrintConfigShowDirectory(t *testing.T) {
	var b strings.Builder
	if err := printConfigShow(&b, t.TempDir()); err == nil {
		t.Fatal("printConfigShow on a directory returned nil")
	}
}

// TestShowFlagPrintsConfig: end-to-end, -show prints the
// named config and exits without starting the router.
func TestShowFlagPrintsConfig(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not available")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	body := "{\"AmsRouter\":{\"Name\":\"ShowE2E\",\"TcpPort\":0,\"UdpPort\":0}}"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(goTool, "run", ".", "-show", "-config", path)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("-show failed: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "ads-router: config "+path) ||
		!strings.Contains(s, "ShowE2E") {
		t.Fatalf("-show output lacks the config:\n%s", s)
	}
	if strings.Contains(s, "Press Ctrl+C") {
		t.Fatalf("-show started the router:\n%s", s)
	}
}

// TestShowFlagMissingConfigFails: an explicitly named
// missing config fails instead of printing the schema.
func TestShowFlagMissingConfigFails(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not available")
	}
	missing := filepath.Join(t.TempDir(), "nope.json")
	cmd := exec.Command(goTool, "run", ".", "-show", "-config", missing)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("-show with missing config exited 0; output:\n%s", out)
	}
	if !strings.Contains(string(out), "router:") {
		t.Fatalf("output lacks the router error prefix:\n%s", out)
	}
}
