package server

import (
	"encoding/binary"
	"fmt"
	"os/exec"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// SetProcessSpawning enables or disables the SYSTEMSERVICE_STARTPROCESS
// group (500). Process spawning is a host-level side effect — the server
// starts the named executable as a child process — so it is disabled until
// a server owner opts in (cmd/adsserver's -enableproc); while disabled the
// group answers ADSERR_SERVICE_NOT_SUPPORTED, like the file service before
// SetFileRoot names a root.
//
// The spawned process outlives the request and the server: it runs
// detached (a background goroutine reaps it, so it never lingers as a
// zombie) and is not stopped by Server.Stop. Set the flag before
// Start/Serve, like the file root and the handler hooks; changing it while
// the server serves is a data race.
func (s *Server) SetProcessSpawning(enabled bool) {
	s.mu.Lock()
	s.procsEnabled = enabled
	s.mu.Unlock()
}

// SharedCores returns the value the last SYSTEMSERVICE_SETNUMPROC write
// stored (0 when none arrived). The Go server has no real-time core
// partitioning, so the group records the count instead of applying it —
// see setNumProc.
func (s *Server) SharedCores() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.numProcs
}

// startProcess serves SYSTEMSERVICE_STARTPROCESS (500) on CmdWrite — the
// WriteReqEx path AdsTool's startprocess command drives (main.cpp:
// RunStartProcess). IOffset carries the options (bit 16 = hidden, which a
// console-less host accepts for wire compatibility); the write data is the
// ads.StartProcessRequest image.
//
// The server starts the application as a child process: the command line
// splits Windows-style (splitCommandLine), a non-empty directory becomes
// the working directory, and an unresolvable executable or a malformed
// request fails the write (ADSERR_DEVICE_ERROR /
// ADSERR_DEVICE_INVALIDPARAM). The process is detached — see
// SetProcessSpawning.
func (s *Server) startProcess(iOffset uint32, data []byte) error {
	s.mu.Lock()
	enabled := s.procsEnabled
	s.mu.Unlock()
	if !enabled {
		return symError(ads.ErrServiceNotSupported.Code,
			"startprocess: process spawning is disabled")
	}
	req, err := ads.ParseStartProcessRequest(data)
	if err != nil {
		return symError(ads.ErrDeviceInvalidParam.Code, err.Error())
	}
	cmd := exec.Command(req.Application, splitCommandLine(req.Commandline)...)
	if req.Directory != "" {
		cmd.Dir = req.Directory
	}
	// The hidden option (IOffset bit StartProcessHiddenShift) has no
	// effect here: a server host without a console has no window to hide.
	if err := cmd.Start(); err != nil {
		return symError(ads.ErrDeviceError.Code,
			fmt.Sprintf("startprocess: %s: %v", req.Application, err))
	}
	// Reap in the background so an exited child never lingers as a
	// zombie; its exit status is not observable over ADS (the reference
	// reports only the start result).
	go func() { _ = cmd.Wait() }()
	return nil
}

// setNumProc serves SYSTEMSERVICE_SETNUMPROC (1200) on CmdWrite — the
// AdsSyncWriteReqEx path RTimeAccess::SetSharedCores drives
// (RTimeAccess.cpp:87): IOffset 0 and a 4-byte little-endian shared-core
// count (0xFFFFFFFF is the reference's "reset, all cores shared" value).
//
// TwinCAT applies the count by partitioning its real-time cores; the Go
// server has none, so the write records the count (SharedCores) and
// succeeds. A wrong offset or size fails with ADSERR_DEVICE_INVALIDPARAM —
// the reference is the only writer and always sends offset 0 with exactly
// four bytes.
func (s *Server) setNumProc(iOffset uint32, data []byte) error {
	if iOffset != 0 {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("setnumproc: offset must be 0, got %d", iOffset))
	}
	if len(data) != 4 {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("setnumproc: want 4 bytes, got %d", len(data)))
	}
	s.mu.Lock()
	s.numProcs = binary.LittleEndian.Uint32(data)
	s.mu.Unlock()
	return nil
}

// splitCommandLine splits a Windows-style command line into arguments:
// whitespace separates, a double-quoted run groups (the quotes are
// dropped), and \" / \\ inside a quoted run are literal. Windows'
// backslash rules outside quotes are not reproduced — Go hands the
// arguments straight to execve, so no backslash escaping is needed — and
// an unterminated quote runs to the end of the line.
//
// The result is a Go argv slice suitable for exec.Command.
func splitCommandLine(cl string) []string {
	var args []string
	i := 0
	for i < len(cl) {
		for i < len(cl) && (cl[i] == ' ' || cl[i] == '\t') {
			i++
		}
		if i >= len(cl) {
			break
		}
		var arg []byte
		for i < len(cl) && cl[i] != ' ' && cl[i] != '\t' {
			if cl[i] != '"' {
				arg = append(arg, cl[i])
				i++
				continue
			}
			i++ // opening quote
			for i < len(cl) && cl[i] != '"' {
				if cl[i] == '\\' && i+1 < len(cl) &&
					(cl[i+1] == '"' || cl[i+1] == '\\') {
					arg = append(arg, cl[i+1])
					i += 2
					continue
				}
				arg = append(arg, cl[i])
				i++
			}
			if i < len(cl) {
				i++ // closing quote
			}
		}
		args = append(args, string(arg))
	}
	return args
}
