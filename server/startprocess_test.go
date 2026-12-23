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

// waitForFile polls for path until it exists or the deadline passes —
// STARTPROCESS reports the start result only, so the tests observe the
// spawned process through a side effect it leaves behind.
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

// startProc builds the STARTPROCESS write data and the CmdWrite payload
// around it, with the options in the offset.
func startProcPayload(iOffset uint32, req ads.StartProcessRequest) []byte {
	data := req.Encode()
	return readPayload(ads.IGrpSysServStartProcess, iOffset, uint32(len(data)), data...)
}

// TestStartProcessDisabled pins the default: without SetProcessSpawning the
// group answers ADSERR_SERVICE_NOT_SUPPORTED, like the file service before
// SetFileRoot — spawning host processes is an opt-in side effect.
func TestStartProcessDisabled(t *testing.T) {
	s := testServer(t)
	_, payload := call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{Application: "/bin/true"}))
	if got := u32At(payload, 0); got != ads.ErrServiceNotSupported.Code {
		t.Errorf("result = 0x%X, want 0x%X (SERVICE_NOT_SUPPORTED)",
			got, ads.ErrServiceNotSupported.Code)
	}
}

// TestStartProcessSpawn drives the enabled group end to end: the request
// starts /bin/sh with a quoted command line that touches a marker file,
// which the test waits for. The hidden option and an explicit working
// directory ride along; a malformed request and an unresolvable executable
// fail the write.
func TestStartProcessSpawn(t *testing.T) {
	// The spawn assertions drive /bin/sh -c "touch ...", a Unix-only command
	// line: Windows has neither /bin/sh nor touch, so exec.Command fails to
	// start and the write returns ErrDeviceError. The STARTPROCESS feature is
	// cross-platform (exec.Command); this test's command line is not. Windows
	// spawn coverage is a follow-up (it needs a Windows-native command line).
	if runtime.GOOS == "windows" {
		t.Skip("STARTPROCESS spawn test uses /bin/sh + touch (Unix-only command line)")
	}
	s := testServer(t)
	s.SetProcessSpawning(true)
	dir := t.TempDir()

	// The quoted run keeps the whole shell script as one argument:
	// splitCommandLine hands -c and the script to exec separately.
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

	// The hidden option (IOffset bit 16, adstool's --hidden) is accepted
	// for wire compatibility — a console-less host has no window to hide.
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

	// A non-empty directory becomes the process's working directory: the
	// marker is touched relative to it.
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

	// A malformed request fails with ADSERR_DEVICE_INVALIDPARAM.
	_, payload = call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{Application: "/bin/sh"})[:10])
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("malformed result = 0x%X, want 0x%X (INVALID_PARAM)",
			got, ads.ErrDeviceInvalidParam.Code)
	}

	// An unresolvable executable fails the write (the start result is the
	// only thing observable over ADS — the process status is not).
	_, payload = call(t, s, ads.CmdWrite, startProcPayload(0,
		ads.StartProcessRequest{Application: "/nonexistent/prog-12345"}))
	if got := u32At(payload, 0); got == 0 {
		t.Error("startprocess of missing executable succeeded, want error")
	}
}

// TestSetNumProc covers SYSTEMSERVICE_SETNUMPROC: the 4-byte LE count is
// recorded (the Go server has no RT cores to partition), and the offset and
// size rules the reference writer (RTimeAccess.cpp:87) always satisfies are
// enforced. The group is harmless, so it stays open while process spawning
// is disabled.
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

	// 0xFFFFFFFF is the reference's "reset, all cores shared" value.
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

// TestSplitCommandLine pins the Windows-style command-line splitting the
// server applies to STARTPROCESS's command line.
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
