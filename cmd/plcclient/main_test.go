package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captureStdout redirects os.Stdout for the duration
// of fn and returns what was written to it. reportf
// prints to both stdout and the report file; tests
// silence the stdout half to keep go test output clean.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatalf("temp file: %v", err)
	}
	os.Stdout = f
	fn()
	os.Stdout = old
	f.Close()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	return string(data)
}

// tempReport creates a report file in a temp dir and
// returns it along with a closer that also returns the
// file contents.
func tempReport(t *testing.T) (*os.File, func() string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "result.md")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create report: %v", err)
	}
	return f, func() string {
		f.Close()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read report: %v", err)
		}
		return string(data)
	}
}

func TestReportfWritesToStdoutAndFile(t *testing.T) {
	report, contents := tempReport(t)
	stdout := captureStdout(t, func() {
		reportf(report, "hello %s %d\n", "world", 42)
	})
	file := contents()
	if !strings.Contains(file, "hello world 42\n") {
		t.Errorf("report file missing formatted line, got %q", file)
	}
	if !strings.Contains(stdout, "hello world 42\n") {
		t.Errorf("stdout missing formatted line, got %q", stdout)
	}
}

func TestTestResultPass(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() {
		ok := testResult(report, "MyOp", nil)
		if !ok {
			t.Error("testResult with nil error must return true")
		}
	})
	file := contents()
	if !strings.Contains(file, "[PASS] MyOp\n") {
		t.Errorf("report missing PASS line, got %q", file)
	}
	if strings.Contains(file, "[FAIL]") {
		t.Errorf("report must not contain FAIL line, got %q", file)
	}
}

func TestTestResultFail(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() {
		ok := testResult(report, "MyOp", errors.New("boom"))
		if ok {
			t.Error("testResult with error must return false")
		}
	})
	file := contents()
	if !strings.Contains(file, "[FAIL] MyOp: boom\n") {
		t.Errorf("report missing FAIL line with error, got %q", file)
	}
}

func TestFinishReportsPass(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() { finish(report, false) })
	file := contents()
	if !strings.Contains(file, "Overall status: PASS") {
		t.Errorf("finish(false) must report PASS, got %q", file)
	}
	if !strings.Contains(file, "## Overall Result") {
		t.Errorf("finish must write Overall Result header, got %q", file)
	}
	if !strings.Contains(file, "Test completed at:") {
		t.Errorf("finish must write completion timestamp, got %q", file)
	}
}

func TestFinishReportsFail(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() { finish(report, true) })
	file := contents()
	if !strings.Contains(file, "Overall status: FAIL") {
		t.Errorf("finish(true) must report FAIL, got %q", file)
	}
}
