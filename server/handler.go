package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
	zalloc "github.com/PeterZerlauth/TwinCAT/server/internal_zalloc"
)

// arenaPool supplies per-call scratch arenas.
// Each checkout is exclusive and reset before reuse.
var arenaPool = sync.Pool{
	New: func() any { return zalloc.NewArena(zalloc.Heap{}, 64*1024) }, // 64 KiB chunks
}

// HandleFrame dispatches one inbound request frame.
// Protocol errors travel in the payload Result code.
func (s *Server) HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error) {
	a := arenaPool.Get().(*zalloc.Arena)
	a.Reset()
	respPayload := s.dispatch(a, src, hdr.CmdId, payload)
	out := make([]byte, len(respPayload))
	copy(out, respPayload)
	arenaPool.Put(a)
	return responseHeader(hdr, out), out, nil
}

// dispatch routes one request frame by cmdId.
// Unknown cmds answer ErrServiceNotSupported.
func (s *Server) dispatch(a *zalloc.Arena, src ads.Addr, cmdId uint16, payload []byte) []byte {
	switch cmdId {
	case ads.CmdReadDeviceInfo:
		return s.deviceInfoPayload()
	case ads.CmdRead:
		return s.handleRead(a, payload)
	case ads.CmdWrite:
		return s.handleWrite(a, payload)
	case ads.CmdReadState:
		return s.handleReadState(a)
	case ads.CmdWriteControl:
		return s.handleWriteControl(a, payload)
	case ads.CmdReadWrite:
		return s.handleReadWrite(a, payload)
	case ads.CmdAddDevNote:
		return s.handleAddDevNote(a, src, payload)
	case ads.CmdDelDevNote:
		return s.handleDelDevNote(a, payload)
	default:
		return resultPayload(a, uint32(ads.ErrServiceNotSupported.Code))
	}
}

// responseHeader swaps the request's addresses.
// ErrorCode stays 0; errors travel in the payload.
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

// handleRead serves one CmdRead request.
// Errors use an 8-byte read-error payload shape.
func (s *Server) handleRead(a *zalloc.Arena, payload []byte) []byte {
	req, tail, err := parseReadRequest(payload)
	if err != nil {
		return readErrorPayload(a, err)
	}
	if name := hookReadName(req.IGroup, tail); name != "" {
		if s.OnReadBySymbol != nil {
			data, err := s.OnReadBySymbol(name, int(req.Size))
			if err != nil && errorCode(err) != 0 {
				return readErrorPayload(a, err)
			}
			return readDataPayload(a, clampRead(data, req.Size))
		}
	} else if s.OnRead != nil {
		data, err := s.OnRead(uint(req.IGroup), uint(req.IOffset), int(req.Size))
		if err != nil && errorCode(err) != 0 {
			return readErrorPayload(a, err)
		}
		return readDataPayload(a, clampRead(data, req.Size))
	}
	data, err := s.read(a, req.IGroup, req.IOffset, req.Size, tail)
	if err != nil {
		return readErrorPayload(a, err)
	}
	return readDataPayload(a, data)
}

func (s *Server) read(a *zalloc.Arena, iGroup, iOffset, size uint32, tail []byte) ([]byte, error) {
	// read resolves one read index group to its bytes.
	// The OnRead hook, when set, serves CmdRead before this.
	switch iGroup {
	case ads.IGrpSymHndByName:
		// A plain READ carries the name in the bytes after
		// the header (AdsDevice.cpp:74-76).
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return nil, err
		}
		h, _ := a.Alloc(4)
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
		// 0xF007: data type and value size as two u32s.
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		sym, err := s.table.Get(name)
		if err != nil {
			return nil, err
		}
		// Value length is the wire size; typeSize would
		// report 0 for variable-length types.
		b, _ := a.Alloc(8)
		binary.LittleEndian.PutUint32(b[0:4], sym.DataType)
		binary.LittleEndian.PutUint32(b[4:8], uint32(len(sym.Value)))
		return clampRead(b, size), nil
	case ads.IGrpSymVersion:
		// 0xF008: version as one u32; every symbol is v1.
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		if _, err := s.table.Get(name); err != nil {
			return nil, err
		}
		b, _ := a.Alloc(4)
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
		b, _ := a.Alloc(8)
		binary.LittleEndian.PutUint32(b[0:4], count)
		binary.LittleEndian.PutUint32(b[4:8], blobSize)
		return clampRead(b, size), nil
	case ads.IGrpRpcMethodInfo:
		// 0xF00E: parameter declarations of one RPC method.
		return s.rpcMethodInfo(tail, size)
	case ads.IGrpSysServState:
		// 240: packed AdsSysServState; only offset 0 served.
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
		b, _ := a.Alloc(2)
		binary.LittleEndian.PutUint16(b, v)
		return clampRead(b, size), nil
	default:
		return nil, symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("read: index group 0x%X", iGroup))
	}
}

// handleWrite serves one CmdWrite request.
func (s *Server) handleWrite(a *zalloc.Arena, payload []byte) []byte {
	req, err := parseWriteRequest(payload)
	if err != nil {
		return resultPayload(a, errorCode(err))
	}
	if req.IGroup == ads.IGrpSymValByName {
		if s.OnWriteBySymbol != nil {
			name, value, err := splitWriteByName(req.Data)
			if err != nil {
				return resultPayload(a, errorCode(err))
			}
			if err := s.OnWriteBySymbol(name, value); err != nil && errorCode(err) != 0 {
				return resultPayload(a, errorCode(err))
			}
			return resultPayload(a, 0)
		}
	} else if s.OnWrite != nil {
		if err := s.OnWrite(uint(req.IGroup), uint(req.IOffset), req.Data); err != nil && errorCode(err) != 0 {
			return resultPayload(a, errorCode(err))
		}
		return resultPayload(a, 0)
	}
	if err := s.write(req.IGroup, req.IOffset, req.Data); err != nil {
		return resultPayload(a, errorCode(err))
	}
	return resultPayload(a, 0)
}
func (s *Server) write(iGroup, iOffset uint32, data []byte) error {

	// write applies one write index group.
	// Value writes trigger ONCHA notifications.
	switch iGroup {
	case ads.IGrpSymValByHnd:
		sym, err := s.table.GetByHandle(iOffset)
		if err != nil {
			return err
		}
		// SetWithOld's old copy is bookkeeping here;
		// ONCHA baselines live in notifyChanged.
		if _, err := s.table.SetWithOld(sym.Name, data); err != nil {
			return err
		}
		s.notifyChanged(sym.Name, data)
		return nil
	case ads.IGrpSymDownload:
		// 0xF00A: blob of AdsSymbolEntry defs, not values.
		return s.table.Download(data)
	case ads.IGrpSymReleaseHnd:
		// AdsLib puts the handle in the data, offset 0.
		h := iOffset
		if len(data) >= 4 {
			h = binary.LittleEndian.Uint32(data[0:4])
		}
		return s.table.Release(h)
	case ads.IGrpSymValByName:
		// 0xF004 write: NUL-terminated name, then value
		// bytes (splitWriteByName).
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
		// 500: spawn a host process; gated by
		// SetProcessSpawning.
		return s.startProcess(iOffset, data)
	case ads.IGrpSysServSetNumProc:
		// 1200: record the shared-core count.
		return s.setNumProc(iOffset, data)
	default:
		return symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("write: index group 0x%X", iGroup))
	}
}

// handleReadState serves CmdReadState.
// The client enforces the exact 8-byte size.
func (s *Server) handleReadState(a *zalloc.Arena) []byte {
	st := s.State()
	b, _ := a.Alloc(8)
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint16(b[4:6], st.AdsState)
	binary.LittleEndian.PutUint16(b[6:8], st.DevState)
	return b
}

// handleWriteControl serves CmdWriteControl.
// Stores the state pair; any values < 20 accepted.
func (s *Server) handleWriteControl(a *zalloc.Arena, payload []byte) []byte {
	req, err := parseWriteControlRequest(payload)
	if err != nil {
		return resultPayload(a, errorCode(err))
	}
	// RECONFIG restarts the device rather than being
	// stored; SysServAccess::Reconfig drives this.
	if req.AdsState == ads.StateReconfig {
		if err := s.Reconfig(req.DevState); err != nil {
			return resultPayload(a, errorCode(err))
		}
		return resultPayload(a, 0)
	}
	if err := s.SetState(req.AdsState, req.DevState); err != nil {
		return resultPayload(a, errorCode(err))
	}
	return resultPayload(a, 0)
}

// handleReadWrite serves one CmdReadWrite request.
// Failures use the 8-byte read-error shape.
func (s *Server) handleReadWrite(a *zalloc.Arena, payload []byte) []byte {
	req, err := parseReadWriteRequest(payload)
	if err != nil {
		return readErrorPayload(a, err)
	}
	if name := hookReadWriteName(req.IGroup, req.WriteData); name != "" {
		if s.OnReadWriteBySymbol != nil {
			data, err := s.OnReadWriteBySymbol(name, int(req.ReadSize), req.WriteData)
			if err != nil && errorCode(err) != 0 {
				return readErrorPayload(a, err)
			}
			return readDataPayload(a, clampRead(data, req.ReadSize))
		}
	} else if s.OnReadWrite != nil {
		data, err := s.OnReadWrite(uint(req.IGroup), uint(req.IOffset), int(req.ReadSize), req.WriteData)
		if err != nil && errorCode(err) != 0 {
			return readErrorPayload(a, err)
		}
		return readDataPayload(a, clampRead(data, req.ReadSize))
	}
	data, err := s.readWrite(a, req)
	if err != nil {
		return readErrorPayload(a, err)
	}
	return readDataPayload(a, data)
}
func (s *Server) readWrite(a *zalloc.Arena, req ads.ReadWriteRequest) ([]byte, error) {

	// readWrite applies one READ_WRITE index group.
	// The OnReadWrite hook takes priority when set.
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
		h, _ := a.Alloc(4)
		binary.LittleEndian.PutUint32(h, sym.Handle)
		return h, nil
	case ads.IGrpSymValByName:
		// 0xF004 read: name as write data, value returned.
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
		// Write-then-read under one table lock; ONCHA
		// notifications fire on the written value.
		out, err := s.table.ReadWrite(sym.Name, req.WriteData)
		if err != nil {
			return nil, err
		}
		s.notifyChanged(sym.Name, out)
		return clampRead(out, req.ReadSize), nil
	case ads.IGrpRpcCall:
		// 0xF00D: invoke one RPC method; args in the
		// write data, results in the read data.
		return s.rpcCall(req)
	case ads.IGrpSysServFOpen, ads.IGrpSysServFClose, ads.IGrpSysServFRead,
		ads.IGrpSysServFWrite, ads.IGrpSysServFDelete, ads.IGrpSysServFRename,
		ads.IGrpSysServFFind:
		// SYSTEMSERVICE_F* file service; disabled until
		// SetFileRoot.
		return s.fileService(req)
	default:
		return nil, symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("read/write: index group 0x%X", req.IGroup))
	}
}

// parseReadRequest parses an AoERequestHeader.
// tail holds the symbol name for name-based groups.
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

// parseWriteRequest parses a write request header.
// Declared size must match the data length.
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

// parseReadWriteRequest parses a read/write header.
// Declared write size must match the data length.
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

// parseWriteControlRequest parses a write-control
// request header and its optional data.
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

// resultPayload builds a {Result u32} payload.
// The buffer lives in a; do not outlive the request.
func resultPayload(a *zalloc.Arena, code uint32) []byte {
	b, _ := a.Alloc(4)
	binary.LittleEndian.PutUint32(b, code)
	return b
}

// readDataPayload builds a READ success payload.
// {Result=0, ReadLength, data}; buffer lives in a.
func readDataPayload(a *zalloc.Arena, data []byte) []byte {
	b, _ := a.Alloc(8 + len(data))
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	copy(b[8:], data)
	return b
}

// readErrorPayload builds a read failure payload.
// Errors must be 8 bytes; the client rejects short.
func readErrorPayload(a *zalloc.Arena, err error) []byte {
	b, _ := a.Alloc(8)
	binary.LittleEndian.PutUint32(b[0:4], errorCode(err))
	// Zero explicitly: arena memory is reused and the
	// client rejects a nonzero ReadLength.
	binary.LittleEndian.PutUint32(b[4:8], 0)
	return b
}

// errorCode lifts the ADS code out of an error.
// Non-ads.Error values report as device errors.
func errorCode(err error) uint32 {
	var ae *ads.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ads.ErrDeviceError.Code
}

// symbolName extracts a symbol name from bytes.
// Tolerates one optional trailing NUL.
func symbolName(b []byte) (string, error) {
	if len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	if len(b) == 0 {
		return "", symError(ads.ErrDeviceInvalidParam.Code, "empty symbol name")
	}
	return string(b), nil
}

// splitWriteByName splits a name/value write
// payload at the first NUL.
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

// hookReadName returns the name for value reads,
// or "" for every other index group.
func hookReadName(iGroup uint32, tail []byte) string {
	switch iGroup {
	case ads.IGrpSymValByName:
		name, err := symbolName(tail)
		if err != nil {
			return ""
		}
		return name
	}
	return ""
}

// hookReadWriteName returns a value read/write's
// symbol name, or "" for other index groups.
func hookReadWriteName(iGroup uint32, writeData []byte) string {
	switch iGroup {
	case ads.IGrpSymValByName:
		name, err := symbolName(writeData)
		if err != nil {
			return ""
		}
		return name
	}
	return ""
}

// clampRead truncates data to the requested size.
// The client rejects read payloads over that size.
func clampRead(data []byte, size uint32) []byte {
	if uint32(len(data)) > size {
		return data[:size]
	}
	return data
}
