package server

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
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

// TestStartProcessSpawn drives the enabled group.
func TestStartProcessSpawn(t *testing.T) {
	// This test's command line is Unix-only.
	if runtime.GOOS == "windows" {
		t.Skip("STARTPROCESS spawn test uses /bin/sh + touch (Unix-only command line)")
	}
	s := testServer(t)
	s.SetProcessSpawning(true)
	dir := t.TempDir()

	// The quoted run keeps the script as one arg.
	marker := filepath.Join(dir, "done")
	_, payload := call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{
			Application: "/bin/sh",
			Commandline: `-c "touch ` + marker + `"`,
		}))
	if got := u32At(payload, 0); got != 0 {
		t.Fatalf("startprocess result = 0x%X, want 0", got)
	}
	waitForFile(t, marker, 5*time.Second)

	// The hidden option is accepted for compatibility.
	hiddenMarker := filepath.Join(dir, "hidden-done")
	_, payload = call(t, s, ads.CmdWrite, startProcPayload(1<<ads.StartProcessHiddenShift,
		ads.StartProcessRequest{
			Application: "/bin/sh",
			Commandline: `-c "touch ` + hiddenMarker + `"`,
		}))
	if got := u32At(payload, 0); got != 0 {
		t.Fatalf("hidden startprocess result = 0x%X, want 0", got)
	}
	waitForFile(t, hiddenMarker, 5*time.Second)

	// Directory becomes the working directory.
	_, payload = call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{
			Application: "/bin/sh",
			Directory:   dir,
			Commandline: `-c "touch rel-done"`,
		}))
	if got := u32At(payload, 0); got != 0 {
		t.Fatalf("directory startprocess result = 0x%X, want 0", got)
	}
	waitForFile(t, filepath.Join(dir, "rel-done"), 5*time.Second)

	// A malformed request is rejected.
	_, payload = call(t, s, ads.CmdWrite, startProcPayload(0,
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
