package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// HandleFrame dispatches one inbound request frame and returns the
// response header and payload. It matches the shape of router.FrameHandler
// without importing router — the server package only speaks the wire
// protocol (roadmap S5).
//
// Protocol-level failures are not Go errors: they travel in the response
// payload's Result code, the AoEResponseHeader pattern the C++ client
// parses. The error return is always nil in v1 and exists for interface
// symmetry (an in-process router would lift it into the header's
// ErrorCode). src is the request's source address: the device-notification
// ADD (0x06) uses it as the push destination (the router restores the
// client's claimed port when it delivers the push back).
func (s *Server) HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error) {
	respPayload := s.dispatch(src, hdr.CmdId, payload)
	return responseHeader(hdr, respPayload), respPayload, nil
}

// dispatch routes one request by cmdId. Device notifications are served
// here: ADD (0x06) registers a watch and DEL (0x07) cancels it; the push
// (0x08) is server-initiated and never arrives inbound. Commands the server
// does not implement (anything unknown, including an inbound 0x08) answer
// ErrServiceNotSupported — a 4-byte {Result} payload, well-formed for the
// client's AoEResponseHeader parse.
func (s *Server) dispatch(src ads.Addr, cmdId uint16, payload []byte) []byte {
	switch cmdId {
	case ads.CmdReadDeviceInfo:
		return s.deviceInfoPayload()
	case ads.CmdRead:
		return s.handleRead(payload)
	case ads.CmdWrite:
		return s.handleWrite(payload)
	case ads.CmdReadState:
		return s.handleReadState()
	case ads.CmdWriteControl:
		return s.handleWriteControl(payload)
	case ads.CmdReadWrite:
		return s.handleReadWrite(payload)
	case ads.CmdAddDevNote:
		return s.handleAddDevNote(src, payload)
	case ads.CmdDelDevNote:
		return s.handleDelDevNote(payload)
	default:
		return resultPayload(uint32(ads.ErrServiceNotSupported.Code))
	}
}

// responseHeader builds the response header for one request: target and
// source swapped (AdsLibUnitTest/main.cpp:1456; the integration mock's
// sendResponse does the same), cmdId and invoke id echoed, StateFlags
// response, Length in sync with the payload (EncodeFrame does not rewrite
// it). ErrorCode stays 0: device errors travel in the payload Result, and
// the client checks the header code first, skipping the payload when set
// (standalone/AmsConnection.cpp:311-315).
func responseHeader(req ads.Header, respPayload []byte) ads.Header {
	return ads.Header{
		TargetNetId: req.SourceNetId,
		TargetPort:  req.SourcePort,
		SourceNetId: req.TargetNetId,
		SourcePort:  req.TargetPort,
		CmdId:       req.CmdId,
		StateFlags:  ads.StateFlagResponse,
		Length:      uint32(len(respPayload)),
		InvokeId:    req.InvokeId,
	}
}

// handleRead serves CmdRead: parse the 12-byte AoERequestHeader, answer
// {Result, ReadLength, data}. A non-nil OnRead hook fully serves the
// request (server.go); otherwise the built-in index groups in read do. A
// hook error means success when nil or ads.NoError; otherwise its code is
// written back to the client. Failures use the 8-byte read-error shape:
// the client parses READ responses as AoEReadResponseHeader (8 bytes) and
// rejects shorter frames with ADSERR_DEVICE_INVALIDSIZE
// (standalone/AmsConnection.cpp:317-323).
func (s *Server) handleRead(payload []byte) []byte {
	req, tail, err := parseReadRequest(payload)
	if err != nil {
		return readErrorPayload(err)
	}
	if name := hookReadName(req.IGroup, tail); name != "" {
		// Name-based read: the symbolic hook's domain. Without the hook the
		// built-in path below serves the request.
		if s.OnReadBySymbol != nil {
			data, err := s.OnReadBySymbol(name, int(req.Size))
			if err != nil && errorCode(err) != 0 {
				return readErrorPayload(err)
			}
			return readDataPayload(clampRead(data, req.Size))
		}
	} else if s.OnRead != nil {
		data, err := s.OnRead(uint(req.IGroup), uint(req.IOffset), int(req.Size))
		if err != nil && errorCode(err) != 0 {
			return readErrorPayload(err)
		}
		return readDataPayload(clampRead(data, req.Size))
	}
	data, err := s.read(req.IGroup, req.IOffset, req.Size, tail)
	if err != nil {
		return readErrorPayload(err)
	}
	return readDataPayload(data)
}

// read resolves one read index group to the bytes the client asked for,
// clamped to size. tail carries the bytes after the request header — the
// symbol name for the name-based groups. This is the built-in path: the
// OnRead hook (server.go), when set, serves CmdRead before this runs.
func (s *Server) read(iGroup, iOffset, size uint32, tail []byte) ([]byte, error) {
	switch iGroup {
	case ads.IGrpSymHndByName:
		// The grounded flow is READ_WRITE (AdsDevice.cpp:74-76); a
		// plain READ carries the name in the bytes after the header
		// (roadmap S3: "payload = name").
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return nil, err
		}
		h := make([]byte, 4)
		binary.LittleEndian.PutUint32(h, sym.Handle)
		return h, nil
	case ads.IGrpSymValByName:
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return nil, err
		}
		return clampRead(sym.Value, size), nil
	case ads.IGrpSymValByHnd:
		sym, err := s.table.GetByHandle(iOffset)
		if err != nil {
			return nil, err
		}
		return clampRead(sym.Value, size), nil
	case ads.IGrpSymInfoByNameEx:
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		entry, err := s.table.InfoByName(name)
		if err != nil {
			return nil, err
		}
		return clampRead(entry, size), nil
	case ads.IGrpSymInfoByName:
		// 0xF007: the symbol's data type and value size as two u32s —
		// the metadata without the full entry header and strings
		// (GO-PORT-ANALYSIS §15.1).
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return nil, err
		}
		// The value's length IS the wire size for every type the table
		// accepts (Add/Download enforce it): fixed-size types match
		// their typeSize, variable-size ones (STRING/WSTRING/BIGTYPE)
		// carry their buffer length — typeSize alone would report 0
		// for those.
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b[0:4], sym.DataType)
		binary.LittleEndian.PutUint32(b[4:8], uint32(len(sym.Value)))
		return clampRead(b, size), nil
	case ads.IGrpSymVersion:
		// 0xF008: the symbol's version as a single u32. v1 has one
		// symbol revision, so every symbol reports version 1; the name
		// still has to resolve (GO-PORT-ANALYSIS §15.2).
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		if _, err := s.table.Get(name); err != nil {
			return nil, err
		}
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, 1)
		return clampRead(b, size), nil
	case ads.IGrpSymUpload:
		blob, err := s.table.UploadBlob()
		if err != nil {
			return nil, err
		}
		return clampRead(blob, size), nil
	case ads.IGrpSymUploadInfo:
		count, blobSize := s.table.UploadInfo()
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b[0:4], count)
		binary.LittleEndian.PutUint32(b[4:8], blobSize)
		return clampRead(b, size), nil
	case ads.IGrpRpcMethodInfo:
		// 0xF00E (server-defined): the parameter declarations of one
		// registered RPC method — the client encodes its arguments with
		// them (rpc.go).
		return s.rpcMethodInfo(tail, size)
	case ads.IGrpSysServState:
		// 240 (SYSTEMSERVICE_SYSSERV_STATE): the packed 16-byte
		// AdsSysServState the SysServAccess client reads (sysserv.go).
		// Only offset 0 — the whole struct — is served; the client always
		// reads it whole.
		if iOffset != 0 {
			return nil, symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("read sysserv offset 0x%X", iOffset))
		}
		s.mu.Lock()
		blob := s.sysServState()
		s.mu.Unlock()
		return clampRead(blob, size), nil
	case ads.IGrpDeviceData:
		st := s.State()
		var v uint16
		switch iOffset {
		case ads.DevDataAdsState:
			v = st.AdsState
		case ads.DevDataDevState:
			v = st.DevState
		default:
			return nil, symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("read devdata offset 0x%X", iOffset))
		}
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, v)
		return clampRead(b, size), nil
	default:
		return nil, symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("read: index group 0x%X", iGroup))
	}
}

// handleWrite serves CmdWrite: parse the 12-byte AoERequestHeader plus
// data, apply the index group write, answer {Result}. A non-nil OnWrite
// hook fully serves the request (server.go); otherwise the built-in
// index groups in write do. A hook error means success when nil or
// ads.NoError; otherwise its code is written back as the Result.
func (s *Server) handleWrite(payload []byte) []byte {
	req, err := parseWriteRequest(payload)
	if err != nil {
		return resultPayload(errorCode(err))
	}
	if req.IGroup == ads.IGrpSymValByName {
		// Name-based write: the symbolic hook's domain. It receives the
		// symbol name and the value bytes that follow it; without the hook
		// the built-in path below serves the request.
		if s.OnWriteBySymbol != nil {
			name, value, err := splitWriteByName(req.Data)
			if err != nil {
				return resultPayload(errorCode(err))
			}
			if err := s.OnWriteBySymbol(name, value); err != nil && errorCode(err) != 0 {
				return resultPayload(errorCode(err))
			}
			return resultPayload(0)
		}
	} else if s.OnWrite != nil {
		if err := s.OnWrite(uint(req.IGroup), uint(req.IOffset), req.Data); err != nil && errorCode(err) != 0 {
			return resultPayload(errorCode(err))
		}
		return resultPayload(0)
	}
	if err := s.write(req.IGroup, req.IOffset, req.Data); err != nil {
		return resultPayload(errorCode(err))
	}
	return resultPayload(0)
}

// write applies one write index group — the built-in path: the OnWrite
// hook (server.go), when set, serves CmdWrite before this runs. Handles
// are stable in v1 (no removal), so resolving a handle to its name and
// writing is race-free. A successful value write triggers the ONCHA
// notifications watching the symbol (notification.go notifyChanged) — the
// write lands before the trigger runs, so a push racing a later write
// still carries this write's value.
func (s *Server) write(iGroup, iOffset uint32, data []byte) error {
	switch iGroup {
	case ads.IGrpSymValByHnd:
		sym, err := s.table.GetByHandle(iOffset)
		if err != nil {
			return err
		}
		// SetWithOld captures the pre-write value atomically; the
		// ONCHA baseline is each notification's last pushed value
		// (notifyChanged), so the old copy is only bookkeeping here.
		if _, err := s.table.SetWithOld(sym.Name, data); err != nil {
			return err
		}
		s.notifyChanged(sym.Name, data)
		return nil
	case ads.IGrpSymDownload:
		// 0xF00A: a blob of AdsSymbolEntry structs (the upload-blob
		// encoding) registering symbol definitions (GO-PORT-ANALYSIS
		// §15.3). The wire carries definitions, not values — see
		// SymbolTable.Download for the registration rules.
		return s.table.Download(data)
	case ads.IGrpSymReleaseHnd:
		// AdsLib puts the handle in the write data with offset 0
		// (AdsDevice.cpp:48); the roadmap's offset convention is
		// accepted as well.
		h := iOffset
		if len(data) >= 4 {
			h = binary.LittleEndian.Uint32(data[0:4])
		}
		return s.table.Release(h)
	case ads.IGrpSymValByName:
		// 0xF004 write: the data after the header carries the
		// NUL-terminated symbol name followed by the value bytes
		// (splitWriteByName). No reference client defines this
		// flow — AdsLib (SymbolAccess.cpp) and counsyl-pyads both
		// write through the handle pair — so the server defines it
		// (2026-12-22, superseding the S3 rejection). The same
		// table rules as the handle path apply: exact value size
		// and the read-only flag, enforced by SetWithOld; a
		// successful write triggers the ONCHA notifications like
		// the handle path does.
		name, value, err := splitWriteByName(data)
		if err != nil {
			return err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return err
		}
		if _, err := s.table.SetWithOld(sym.Name, value); err != nil {
			return err
		}
		s.notifyChanged(sym.Name, value)
		return nil
	case ads.IGrpSysServStartProcess:
		// 500: spawn a host process (startprocess.go); gated by
		// SetProcessSpawning.
		return s.startProcess(iOffset, data)
	case ads.IGrpSysServSetNumProc:
		// 1200: record the shared-core count (startprocess.go); the Go
		// server has no RT cores to partition.
		return s.setNumProc(iOffset, data)
	default:
		// Unknown index groups are rejected. Name-based writes
		// (0xF004) are served above; the earlier rejection
		// (roadmap S3 decision 2026-12-22) is superseded by the
		// user request that landed the same day.
		return symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("write: index group 0x%X", iGroup))
	}
}

// handleReadState serves CmdReadState: {Result, AdsState, DevState},
// exactly 8 bytes — the client enforces that size (roadmap S3; the
// FakeTarget response shape, AdsLibUnitTest/main.cpp:1438-1442).
func (s *Server) handleReadState() []byte {
	st := s.State()
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint16(b[4:6], st.AdsState)
	binary.LittleEndian.PutUint16(b[6:8], st.DevState)
	return b
}

// handleWriteControl serves CmdWriteControl: parse the 8-byte
// AdsWriteCtrlRequest (AmsHeader.h:78-90) plus optional data, store the
// state pair (any values < 20 are accepted — roadmap S1 decision) and
// answer {Result}.
func (s *Server) handleWriteControl(payload []byte) []byte {
	req, err := parseWriteControlRequest(payload)
	if err != nil {
		return resultPayload(errorCode(err))
	}
	// ADSSTATE_RECONFIG is not a steady state: writing it restarts the
	// device (SysServAccess::Reconfig drives exactly this), so it bumps
	// the restart counter and lands in CONFIG instead of being stored.
	if req.AdsState == ads.StateReconfig {
		if err := s.Reconfig(req.DevState); err != nil {
			return resultPayload(errorCode(err))
		}
		return resultPayload(0)
	}
	if err := s.SetState(req.AdsState, req.DevState); err != nil {
		return resultPayload(errorCode(err))
	}
	return resultPayload(0)
}

// handleReadWrite serves CmdReadWrite: the name→handle lookup (0xF003 —
// the flow AdsDevice::GetHandle uses, with the name as write data) and
// atomic value read+write (0xF005). A non-nil OnReadWrite hook fully
// serves the request (server.go); otherwise the built-in index groups in
// readWrite do. A hook error means success when nil or ads.NoError;
// otherwise its code is written back. Same 8-byte error shape as reads.
func (s *Server) handleReadWrite(payload []byte) []byte {
	req, err := parseReadWriteRequest(payload)
	if err != nil {
		return readErrorPayload(err)
	}
	if name := hookReadWriteName(req.IGroup, req.WriteData); name != "" {
		// Name-based read/write: the symbolic hook's domain. Without the
		// hook the built-in path below serves the request.
		if s.OnReadWriteBySymbol != nil {
			data, err := s.OnReadWriteBySymbol(name, int(req.ReadSize), req.WriteData)
			if err != nil && errorCode(err) != 0 {
				return readErrorPayload(err)
			}
			return readDataPayload(clampRead(data, req.ReadSize))
		}
	} else if s.OnReadWrite != nil {
		data, err := s.OnReadWrite(uint(req.IGroup), uint(req.IOffset), int(req.ReadSize), req.WriteData)
		if err != nil && errorCode(err) != 0 {
			return readErrorPayload(err)
		}
		return readDataPayload(clampRead(data, req.ReadSize))
	}
	data, err := s.readWrite(req)
	if err != nil {
		return readErrorPayload(err)
	}
	return readDataPayload(data)
}

// readWrite applies one READ_WRITE index group — the built-in path: the
// OnReadWrite hook (server.go), when set, serves CmdReadWrite before this
// runs.
func (s *Server) readWrite(req ads.ReadWriteRequest) ([]byte, error) {
	switch req.IGroup {
	case ads.IGrpSymHndByName:
		name, err := symbolName(req.WriteData)
		if err != nil {
			return nil, err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return nil, err
		}
		h := make([]byte, 4)
		binary.LittleEndian.PutUint32(h, sym.Handle)
		return h, nil
	case ads.IGrpSymValByName:
		// counsyl-pyads's read_by_name: READ_WRITE with the name as
		// write data (NUL-terminated) and the value as read data.
		// Read-only — the TX1000 table documents 0xF004 as
		// READ_SYMVAL_BYNAME ("the response contains the variable
		// value").
		name, err := symbolName(req.WriteData)
		if err != nil {
			return nil, err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return nil, err
		}
		return clampRead(sym.Value, req.ReadSize), nil
	case ads.IGrpSymValByHnd:
		sym, err := s.table.GetByHandle(req.IOffset)
		if err != nil {
			return nil, err
		}
		// Write-then-read under one table lock; the post-write value
		// is what comes back (SymbolTable.ReadWrite). A successful
		// value write also triggers the ONCHA notifications watching
		// the symbol, exactly as the CMD_WRITE path does.
		out, err := s.table.ReadWrite(sym.Name, req.WriteData)
		if err != nil {
			return nil, err
		}
		s.notifyChanged(sym.Name, out)
		return clampRead(out, req.ReadSize), nil
	case ads.IGrpRpcCall:
		// 0xF00D (server-defined): invoke one registered RPC method —
		// arguments in the write data, return value and OUT parameters in
		// the read data (rpc.go). The response is structured, so rpcCall
		// rejects an undersized read buffer instead of clamping.
		return s.rpcCall(req)
	case ads.IGrpSysServFOpen, ads.IGrpSysServFClose, ads.IGrpSysServFRead,
		ads.IGrpSysServFWrite, ads.IGrpSysServFDelete, ads.IGrpSysServFRename,
		ads.IGrpSysServFFind:
		// SYSTEMSERVICE_F* (120-123/131-133): the file service the
		// AdsFile client drives (adsfile.go). Disabled until SetFileRoot.
		return s.fileService(req)
	default:
		return nil, symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("read/write: index group 0x%X", req.IGroup))
	}
}

// parseReadRequest parses the 12-byte AoERequestHeader (AmsHeader.h:41-64).
// tail is everything after it: the symbol name for the name-based index
// groups. AdsLib sends the name without a trailing NUL (AdsDevice.cpp:74-76),
// counsyl-pyads sends one with — symbolName tolerates both.
func parseReadRequest(payload []byte) (ads.ReadRequest, []byte, error) {
	if len(payload) < 12 {
		return ads.ReadRequest{}, nil,
			symError(ads.ErrDeviceInvalidParam.Code, "read: payload shorter than 12 bytes")
	}
	req := ads.ReadRequest{
		IGroup:  binary.LittleEndian.Uint32(payload[0:4]),
		IOffset: binary.LittleEndian.Uint32(payload[4:8]),
		Size:    binary.LittleEndian.Uint32(payload[8:12]),
	}
	return req, payload[12:], nil
}

// parseWriteRequest parses the 12-byte AoERequestHeader plus its write
// data; the declared size must match the bytes actually present.
func parseWriteRequest(payload []byte) (ads.WriteRequest, error) {
	if len(payload) < 12 {
		return ads.WriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write: payload shorter than 12 bytes")
	}
	req := ads.WriteRequest{
		IGroup:  binary.LittleEndian.Uint32(payload[0:4]),
		IOffset: binary.LittleEndian.Uint32(payload[4:8]),
		Size:    binary.LittleEndian.Uint32(payload[8:12]),
		Data:    payload[12:],
	}
	if req.Size != uint32(len(req.Data)) {
		return ads.WriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write: declared size does not match data length")
	}
	return req, nil
}

// parseReadWriteRequest parses the 16-byte AoEReadWriteReqHeader
// (AmsHeader.h:66-76) plus its write data; the declared write size must
// match the bytes actually present.
func parseReadWriteRequest(payload []byte) (ads.ReadWriteRequest, error) {
	if len(payload) < 16 {
		return ads.ReadWriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "read/write: payload shorter than 16 bytes")
	}
	req := ads.ReadWriteRequest{
		IGroup:    binary.LittleEndian.Uint32(payload[0:4]),
		IOffset:   binary.LittleEndian.Uint32(payload[4:8]),
		ReadSize:  binary.LittleEndian.Uint32(payload[8:12]),
		WriteSize: binary.LittleEndian.Uint32(payload[12:16]),
		WriteData: payload[16:],
	}
	if req.WriteSize != uint32(len(req.WriteData)) {
		return ads.ReadWriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "read/write: declared write size does not match data length")
	}
	return req, nil
}

// parseWriteControlRequest parses the 8-byte AdsWriteCtrlRequest header
// (AmsHeader.h:78-90) plus its optional data.
func parseWriteControlRequest(payload []byte) (ads.WriteControlRequest, error) {
	if len(payload) < 8 {
		return ads.WriteControlRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write control: payload shorter than 8 bytes")
	}
	req := ads.WriteControlRequest{
		AdsState: binary.LittleEndian.Uint16(payload[0:2]),
		DevState: binary.LittleEndian.Uint16(payload[2:4]),
		Data:     payload[8:],
	}
	dataLen := binary.LittleEndian.Uint32(payload[4:8])
	if dataLen != uint32(len(req.Data)) {
		return ads.WriteControlRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write control: declared data length does not match")
	}
	return req, nil
}

// resultPayload builds a {Result u32} payload — the AoEResponseHeader the
// client parses for WRITE/WRITE_CONTROL and every non-read failure.
func resultPayload(code uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, code)
	return b
}

// readDataPayload builds a READ/READ_WRITE success payload:
// {Result=0, ReadLength, data}.
func readDataPayload(data []byte) []byte {
	b := make([]byte, 8, 8+len(data))
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	return append(b, data...)
}

// readErrorPayload builds the READ/READ_WRITE failure payload:
// {Result=code, ReadLength=0}. READ responses must be at least 8 bytes —
// the client parses them as AoEReadResponseHeader and rejects shorter
// frames with ADSERR_DEVICE_INVALIDSIZE — so even a bare error carries the
// zero read length.
func readErrorPayload(err error) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:4], errorCode(err))
	return b
}

// errorCode lifts the ADS protocol code out of an error; anything that is
// not an *ads.Error (none arise in v1) reports as a device error.
func errorCode(err error) uint32 {
	var ae *ads.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ads.ErrDeviceError.Code
}

// symbolName extracts a symbol name from request bytes, tolerating one
// optional trailing NUL (roadmap S3: real clients differ). An empty name
// is a bad payload, not a missing symbol.
func symbolName(b []byte) (string, error) {
	if len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	if len(b) == 0 {
		return "", symError(ads.ErrDeviceInvalidParam.Code, "empty symbol name")
	}
	return string(b), nil
}

// splitWriteByName splits a 0xF004 write payload's data into the symbol
// name and the value bytes that follow it: the name is NUL-terminated
// and the first NUL ends it (ADS names are NUL-free C strings, so the
// value may contain any bytes, NULs included). A payload without a NUL
// or with an empty name is a bad payload, not a missing symbol.
func splitWriteByName(data []byte) (string, []byte, error) {
	i := bytes.IndexByte(data, 0)
	if i < 0 {
		return "", nil, symError(ads.ErrDeviceInvalidParam.Code,
			"write by name: payload missing NUL after the symbol name")
	}
	name := string(data[:i])
	if name == "" {
		return "", nil, symError(ads.ErrDeviceInvalidParam.Code, "empty symbol name")
	}
	return name, data[i+1:], nil
}

// hookReadName returns the symbol name a name-based read index group
// carries in its request tail, or "" when the group is not name-based.
// The dispatch uses it to hand the name to OnReadBySymbol.
func hookReadName(iGroup uint32, tail []byte) string {
	switch iGroup {
	case ads.IGrpSymHndByName, ads.IGrpSymValByName, ads.IGrpSymInfoByNameEx,
		ads.IGrpSymInfoByName, ads.IGrpSymVersion:
		name, err := symbolName(tail)
		if err != nil {
			return ""
		}
		return name
	}
	return ""
}

// hookReadWriteName returns the symbol name a name-based read/write index
// group carries in its write data, or "" when the group is not name-based.
// The dispatch uses it to hand the name to OnReadWriteBySymbol.
func hookReadWriteName(iGroup uint32, writeData []byte) string {
	switch iGroup {
	case ads.IGrpSymHndByName, ads.IGrpSymValByName:
		name, err := symbolName(writeData)
		if err != nil {
			return ""
		}
		return name
	}
	return ""
}

// clampRead truncates data to the requested read size: the server never
// sends more than the client asked for — the C++ client rejects read
// payloads over 8 + requested with ADSERR_DEVICE_INVALIDSIZE
// (standalone/AmsConnection.cpp:325-332).
func clampRead(data []byte, size uint32) []byte {
	if uint32(len(data)) > size {
		return data[:size]
	}
	return data
}
