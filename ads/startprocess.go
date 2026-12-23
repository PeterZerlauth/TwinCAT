package ads

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// StartProcessHiddenShift is the bit adstool's startprocess packs the
// --hidden option into for IOffset (main.cpp: opts = hidden << 16). The
// server accepts it for wire compatibility; a console-less host has no
// window to hide.
const StartProcessHiddenShift = 16

// StartProcessRequest is the SYSTEMSERVICE_STARTPROCESS write data — the
// AdsStartProcessHeader of adstool's RunStartProcess (main.cpp:751): three
// little-endian lengths followed by the NUL-terminated application,
// directory and command line. Empty strings still carry their terminator,
// so the image is always at least 15 bytes.
type StartProcessRequest struct {
	// Application is the executable to start (adstool's <application>
	// argument; the server resolves it like exec.Command does).
	Application string
	// Directory is the process's working directory; empty means the
	// server's own working directory.
	Directory string
	// Commandline is the argument string handed to the process, split
	// Windows-style by the server (whitespace separates, double quotes
	// group). Empty means no arguments.
	Commandline string
}

// Encode builds the wire image: the three lengths, then each string
// NUL-terminated.
func (r StartProcessRequest) Encode() []byte {
	buf := make([]byte, 12,
		12+len(r.Application)+len(r.Directory)+len(r.Commandline)+3)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(r.Application)))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(r.Directory)))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(len(r.Commandline)))
	buf = append(buf, r.Application...)
	buf = append(buf, 0)
	buf = append(buf, r.Directory...)
	buf = append(buf, 0)
	buf = append(buf, r.Commandline...)
	buf = append(buf, 0)
	return buf
}

// ParseStartProcessRequest decodes the write data back, rejecting anything
// that is not exactly the image Encode produces: the declared lengths must
// sum to the payload, every string must end at its NUL terminator, and no
// string may carry an embedded NUL (the reference client builds the image
// from argv strings, which never do). The server maps the error to
// ADSERR_DEVICE_INVALIDPARAM.
func ParseStartProcessRequest(data []byte) (StartProcessRequest, error) {
	if len(data) < 12 {
		return StartProcessRequest{},
			fmt.Errorf("start process: payload too short: %d < 12", len(data))
	}
	appLen := uint64(binary.LittleEndian.Uint32(data[0:4]))
	dirLen := uint64(binary.LittleEndian.Uint32(data[4:8]))
	cmdLen := uint64(binary.LittleEndian.Uint32(data[8:12]))
	// 12 header bytes plus three strings, each with its terminator.
	total := 12 + appLen + dirLen + cmdLen + 3
	if uint64(len(data)) != total {
		return StartProcessRequest{}, fmt.Errorf(
			"start process: length mismatch: header declares %d bytes, payload has %d",
			total, len(data))
	}
	appTerm := 12 + appLen
	dirTerm := appTerm + 1 + dirLen
	if data[appTerm] != 0 || data[dirTerm] != 0 || data[len(data)-1] != 0 {
		return StartProcessRequest{},
			errors.New("start process: missing string terminator")
	}
	app := string(data[12:appTerm])
	dir := string(data[appTerm+1 : dirTerm])
	cmd := string(data[dirTerm+1 : len(data)-1])
	for name, s := range map[string]string{
		"application": app, "directory": dir, "command line": cmd,
	} {
		for i := 0; i < len(s); i++ {
			if s[i] == 0 {
				return StartProcessRequest{}, fmt.Errorf(
					"start process: %s contains an embedded NUL", name)
			}
		}
	}
	return StartProcessRequest{Application: app, Directory: dir, Commandline: cmd}, nil
}
