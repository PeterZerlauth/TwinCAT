package server

import (
	"encoding/binary"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// waitForFile polls for path until it exists.
func waitForFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("spawned process never created %s", path)
}

// startProcPayload builds a STARTPROCESS payload.
func startProcPayload(iOffset uint32, req ads.StartProcessRequest) []byte {
	data := req.Encode()
	return readPayload(ads.IGrpSysServStartProcess, iOffset, uint32(len(data)), data...)
}

// TestStartProcessDisabled pins the default.
func TestStartProcessDisabled(t *testing.T) {
	s := testServer(t)
	_, payload := call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{Application: "/bin/true"}))
	if got := u32At(payload, 0); got != ads.ErrServiceNotSupported.Code {
		t.Errorf("result = 0x%X, want 0x%X (SERVICE_NOT_SUPPORTED)",
			got, ads.ErrServiceNotSupported.Code)
	}
}

// helperMarker is set only when TestStartProcessSpawn runs
// this binary as its spawn helper (see TestHelperSpawn).
var helperMarker = flag.String("helper-marker", "",
	"spawn-helper marker file (internal)")

// TestStartProcessSpawn drives the enabled group.
func TestStartProcessSpawn(t *testing.T) {
	s := testServer(t)
	s.SetProcessSpawning(true)
	dir := t.TempDir()

	// The spawned process is this test binary in helper mode
	// (TestHelperSpawn): no shell needed, so the test runs on
	// every OS.
	spawn := func(t *testing.T, iOffset uint32, workDir, marker string) {
		t.Helper()
		exe, err := os.Executable()
		if err != nil {
			t.Fatalf("os.Executable: %v", err)
		}
		_, payload := call(t, s, ads.CmdWrite, startProcPayload(iOffset,
			ads.StartProcessRequest{
				Application: exe,
				Directory:   workDir,
				Commandline: "-test.run=TestHelperSpawn -helper-marker=" + marker,
			}))
		if got := u32At(payload, 0); got != 0 {
			t.Fatalf("startprocess result = 0x%X, want 0", got)
		}
	}

	// A plain spawn creates the marker file.
	marker := filepath.Join(dir, "done")
	spawn(t, 0, "", marker)
	waitForFile(t, marker, 5*time.Second)

	// The hidden option is accepted for compatibility.
	hiddenMarker := filepath.Join(dir, "hidden-done")
	spawn(t, 1<<ads.StartProcessHiddenShift, "", hiddenMarker)
	waitForFile(t, hiddenMarker, 5*time.Second)

	// Directory becomes the working directory: the helper's
	// relative marker lands inside it.
	spawn(t, 0, dir, "rel-done")
	waitForFile(t, filepath.Join(dir, "rel-done"), 5*time.Second)

	// A malformed request is rejected.
	_, payload := call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{Application: "/bin/sh"})[:10])
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("malformed result = 0x%X, want 0x%X (INVALID_PARAM)",
			got, ads.ErrDeviceInvalidParam.Code)
	}

	// An unresolvable executable fails the write.
	_, payload = call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{Application: "/nonexistent/prog-12345"}))
	if got := u32At(payload, 0); got == 0 {
		t.Error("startprocess of missing executable succeeded, want error")
	}
}

// TestHelperSpawn is the process TestStartProcessSpawn
// launches: it writes the marker file from -helper-marker.
// A plain suite run leaves the flag empty and passes idle.
func TestHelperSpawn(t *testing.T) {
	if *helperMarker == "" {
		return
	}
	if err := os.WriteFile(*helperMarker, []byte("spawned"), 0o600); err != nil {
		t.Fatalf("helper: write %s: %v", *helperMarker, err)
	}
}

// TestIsAbsolutePath pins the absolute-path validation:
// '/'-led paths everywhere, drive/UNC paths on Windows.
func TestIsAbsolutePath(t *testing.T) {
	cases := []struct {
		in      string
		want    bool
		windows bool // case only meaningful on Windows
	}{
		{in: "/", want: true},
		{in: "/bin/sh", want: true},
		{in: "", want: false},
		{in: "prog", want: false},
		{in: "rel/prog", want: false},
		{in: "./prog", want: false},
		{in: `C:\Windows\cmd.exe`, want: true, windows: true},
		{in: `C:/Windows/cmd.exe`, want: true, windows: true},
		{in: `\\server\share\prog.exe`, want: true, windows: true},
		{in: `\\?\C:\prog.exe`, want: true, windows: true},
		{in: `C:rel\prog.exe`, want: false, windows: true}, // drive-relative
	}
	for _, c := range cases {
		if c.windows && runtime.GOOS != "windows" {
			continue
		}
		if got := isAbsolutePath(c.in); got != c.want {
			t.Errorf("isAbsolutePath(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestSetNumProc covers SETNUMPROC.
func TestSetNumProc(t *testing.T) {
	s := testServer(t)
	setNum := func(iofs uint32, data []byte) uint32 {
		_, payload := call(t, s, ads.CmdWrite,
			readPayload(ads.IGrpSysServSetNumProc, iofs, uint32(len(data)), data...))
		return u32At(payload, 0)
	}

	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], 6)
	if got := setNum(0, b[:]); got != 0 {
		t.Fatalf("setnumproc result = 0x%X, want 0", got)
	}
	if got := s.SharedCores(); got != 6 {
		t.Errorf("SharedCores = %d, want 6", got)
	}

	// 0xFFFFFFFF resets to all cores shared.
	binary.LittleEndian.PutUint32(b[:], 0xFFFFFFFF)
	if got := setNum(0, b[:]); got != 0 {
		t.Fatalf("reset setnumproc result = 0x%X, want 0", got)
	}
	if got := s.SharedCores(); got != 0xFFFFFFFF {
		t.Errorf("SharedCores = %#X, want 0xFFFFFFFF", got)
	}

	if got := setNum(1, b[:]); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("offset 1 result = 0x%X, want 0x%X (INVALID_PARAM)",
			got, ads.ErrDeviceInvalidParam.Code)
	}
	if got := setNum(0, b[:3]); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("3-byte write result = 0x%X, want 0x%X (INVALID_PARAM)",
			got, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestSplitCommandLine pins command-line splitting.
func TestSplitCommandLine(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{"ls", []string{"ls"}},
		{"ls -l /tmp", []string{"ls", "-l", "/tmp"}},
		{"ls   -l", []string{"ls", "-l"}}, // runs of whitespace separate once
		{"ls\t-l", []string{"ls", "-l"}},
		{`-c "echo done > /tmp/x"`, []string{"-c", "echo done > /tmp/x"}},
		{`a "b c" d`, []string{"a", "b c", "d"}},
		{`""`, []string{""}}, // an empty quoted run is one empty argument
		{`"unterminated`, []string{"unterminated"}},
		{`"a\"b" c`, []string{`a"b`, "c"}}, // \" inside a quoted run is literal
	}
	for _, c := range cases {
		got := splitCommandLine(c.in)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("splitCommandLine(%q) = %q, want %q", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("splitCommandLine(%q) = %q, want %q", c.in, got, c.want)
				break
			}
		}
	}
}
