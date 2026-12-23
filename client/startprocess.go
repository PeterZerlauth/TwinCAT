package client

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// StartProcess asks the server's system service to start a process — the
// Go counterpart of adstool's startprocess command (SYSTEMSERVICE_START-
// PROCESS, index group 500). Like AdsDevice::WriteReqEx (main.cpp
// RunStartProcess), the request rides CmdWrite: the write data is the
// ads.StartProcessRequest image (three NUL-terminated strings with their
// lengths) and IOffset carries the options — hidden sets the --hidden bit
// (bit 16), which a console-less server host accepts for wire compatibility.
//
// The server starts the process detached and reports only the start result;
// the process's own status is not observable over ADS. Spawning must be
// enabled on the server (server.SetProcessSpawning / adsserver -enableproc)
// — while disabled the call fails with ads.ErrServiceNotSupported.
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
	return c.WriteRaw(ads.IGrpSysServStartProcess, offset, req.Encode())
}

// SetNumProc records a shared-core count on the server (SYSTEMSERVICE_SET-
// NUMPROC, index group 1200) — the Go counterpart of RTimeAccess::
// SetSharedCores (RTimeAccess.cpp:87): a CmdWrite at offset 0 with the
// count as 4-byte little-endian value, 0xFFFFFFFF meaning "reset, all
// cores shared". TwinCAT applies the count by partitioning its real-time
// cores; the Go server has none, so it stores the value (server.SharedCores)
// and answers success.
func (c *Client) SetNumProc(sharedCores uint32) error {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], sharedCores)
	return c.WriteRaw(ads.IGrpSysServSetNumProc, 0, b[:])
}
