package client

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// StartProcess asks the server's system service to
// start a process (SYSTEMSERVICE_STARTPROCESS).
func (c *Client) StartProcess(application, directory, commandline string, hidden bool) error {
	var offset uint32
	if hidden {
		offset = 1 << ads.StartProcessHiddenShift
	}
	req := ads.StartProcessRequest{
		Application: application,
		Directory:   directory,
		Commandline: commandline,
	}
	return c.Write(ads.IGrpSysServStartProcess, offset, req.Encode())
}

// SetNumProc records a shared-core count on the server
// (SETNUMPROC); 0xFFFFFFFF resets to all shared.
func (c *Client) SetNumProc(sharedCores uint32) error {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], sharedCores)
	return c.Write(ads.IGrpSysServSetNumProc, 0, b[:])
}
