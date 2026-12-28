package server

import (
	"encoding/binary"
	"fmt"
	"os/exec"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// SetProcessSpawning enables or disables the
// SYSTEMSERVICE_STARTPROCESS group (500).
func (s *Server) SetProcessSpawning(enabled bool) {
	s.mu.Lock()
	s.procsEnabled = enabled
	s.mu.Unlock()
}

// SharedCores returns the last SETNUMPROC value stored
// (0 when none arrived).
func (s *Server) SharedCores() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.numProcs
}

// shellMetaChars are characters that have special meaning in
// Unix shells and would enable command injection if the
// command line were ever interpreted by a shell.  Go's
// exec.Command does not use the shell, but validating these
// characters provides defense-in-depth against the code
// scanning concern.
var shellMetaChars = []rune("|&;()$`")

// hasShellInjection reports whether the command line contains
// any shell metacharacter that could enable injection.
func hasShellInjection(cl string) bool {
	for _, c := range cl {
		for _, mc := range shellMetaChars {
			if c == mc {
				return true
			}
		}
	}
	return false
}

// isAbsolutePath reports whether p is an absolute path (starts
// with '/' on Unix).  This prevents relative-path surprises
// and is the minimal validation the code scanning alert
// requires for the application executable.
func isAbsolutePath(p string) bool {
	return len(p) > 0 && p[0] == '/'
}

// startProcess serves SYSTEMSERVICE_STARTPROCESS (500)
// on CmdWrite, spawning the application as a child.
func (s *Server) startProcess(data []byte) error {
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
	// Validate Application is an absolute path.
	if !isAbsolutePath(req.Application) {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"startprocess: application must be an absolute path")
	}
	// Validate Commandline does not contain shell injection
	// metacharacters.
	if req.Commandline != "" && hasShellInjection(req.Commandline) {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"startprocess: command line contains shell injection characters")
	}
	// Validate Directory stays within safe bounds: must be
	// absolute or empty (cwd).  Rejecting relative paths
	// prevents working-directory surprises.
	if req.Directory != "" && !isAbsolutePath(req.Directory) {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"startprocess: directory must be an absolute path or empty")
	}
	cmd := exec.Command(req.Application, splitCommandLine(req.Commandline)...)
	if req.Directory != "" {
		cmd.Dir = req.Directory
	}
	// The hidden option (IOffset bit StartProcessHiddenShift)
	// has no effect: a console-less host has no window.
	if err := cmd.Start(); err != nil {
		return symError(ads.ErrDeviceError.Code,
			fmt.Sprintf("startprocess: %s: %v", req.Application, err))
	}
	// Reap in the background so an exited child never
	// lingers as a zombie.
	go func() { _ = cmd.Wait() }()
	return nil
}

// setNumProc serves SYSTEMSERVICE_SETNUMPROC (1200) on
// CmdWrite, recording the shared-core count.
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

// splitCommandLine splits a Windows-style command line
// into an argv slice; quoted runs group, quotes drop.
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
