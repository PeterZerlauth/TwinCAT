package ads

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// StartProcessHiddenShift is adstool's --hidden bit
// for IOffset; accepted for wire compatibility.
const StartProcessHiddenShift = 16

// StartProcessRequest is the STARTPROCESS write data.
// Three LE lengths, then NUL-terminated strings.
type StartProcessRequest struct {
	// Application is the executable to start.
	Application string
	// Directory is the working directory; empty means cwd.
	Directory string
	// Commandline is the process argument string.
	// Split Windows-style; empty means no arguments.
	Commandline string
}

// Encode builds the wire image: three LE lengths,
// then each string NUL-terminated.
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

// ParseStartProcessRequest decodes the write data,
// rejecting anything Encode would not produce.
func ParseStartProcessRequest(data []byte) (StartProcessRequest, error) {
	if len(data) < 12 {
		return StartProcessRequest{},
			fmt.Errorf("start process: payload too short: %d < 12", len(data))
	}
	appLen := uint64(binary.LittleEndian.Uint32(data[0:4]))
	dirLen := uint64(binary.LittleEndian.Uint32(data[4:8]))
	cmdLen := uint64(binary.LittleEndian.Uint32(data[8:12]))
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
