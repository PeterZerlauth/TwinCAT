package server

import (
	"encoding/binary"
	"fmt"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// utf8CodePage is the v3 upload-info encoding code page;
// all wire strings are UTF-8 (C# InstancePathEncoding).
const utf8CodePage = 65001

// handleRead serves one CmdRead request.
// Errors use an 8-byte read-error payload shape.
func (s *Server) handleRead(payload []byte) []byte {
	req, tail, err := parseReadRequest(payload)
	if err != nil {
		return s.readErrorPayload(err)
	}
	// hookReadName allocates; only pay for it when a hook
	// is set. read() extracts its own copy for the lookup.
	var name string
	if s.OnReadBySymbol != nil || s.OnRead != nil {
		name = hookReadName(req.IGroup, tail)
	}
	if name != "" && s.OnReadBySymbol != nil {
		data, err := s.OnReadBySymbol(name, int(req.Size))
		if err != nil && ads.ErrorCode(err) != 0 {
			return s.readErrorPayload(err)
		}
		return s.readDataPayload(clampRead(data, req.Size))
	}
	if name == "" && s.OnRead != nil {
		data, err := s.OnRead(uint(req.IGroup), uint(req.IOffset), int(req.Size))
		if err != nil && ads.ErrorCode(err) != 0 {
			return s.readErrorPayload(err)
		}
		return s.readDataPayload(clampRead(data, req.Size))
	}
	data, err := s.read(req.IGroup, req.IOffset, req.Size, tail)
	if err != nil {
		return s.readErrorPayload(err)
	}
	return s.readDataPayload(data)
}

// readWatched reads a raw watch through the same
// hook-aware path that CmdRead uses.
func (s *Server) readWatched(iGroup, iOffset, size uint32) ([]byte, error) {
	if s.OnRead != nil {
		data, err := s.OnRead(uint(iGroup), uint(iOffset), int(size))
		if err != nil && ads.ErrorCode(err) != 0 {
			return nil, err
		}
		return clampRead(data, size), nil
	}
	return s.read(iGroup, iOffset, size, nil)
}

//nolint:gocyclo,funlen // command dispatch: one case per index group
func (s *Server) read(iGroup, iOffset, size uint32, tail []byte) ([]byte, error) {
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
		h := make([]byte, 4)
		binary.LittleEndian.PutUint32(h, sym.Handle)
		return h, nil
	case ads.IGrpSymValByName:
		name, err := symbolName(tail)
		if err != nil {
			return nil, err
		}
		value, err := s.table.valueByName(name)
		if err != nil {
			return nil, err
		}
		return clampRead(value, size), nil
	case ads.IGrpSymValByHnd:
		value, err := s.table.valueByHandle(iOffset)
		if err != nil {
			return nil, err
		}
		return clampRead(value, size), nil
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
		b := make([]byte, 8)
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
	case ads.IGrpSymUploadInfo2:
		// 0xF00F: v3 upload info; a short read is the
		// invalid-size error (C# AdsSymbolicServer).
		if size < 64 {
			return nil, symError(ads.ErrInvalidSize.Code,
				"read upload info2: size < 64")
		}
		symCount, symSize, dtCount, dtSize := s.table.UploadInfo2()
		flags := uint32(0)
		if strconv.IntSize == 64 {
			flags |= ads.UploadFlag64BitPlatform
		}
		// Base types are not in the blob; clients fall
		// back to their built-in type set.
		return ads.EncodeUploadInfoV3(symCount, symSize,
			dtCount, dtSize, utf8CodePage, flags), nil
	case ads.IGrpSymDTUpload:
		// 0xF00E: data type blob; the low 31 bits of the
		// offset resume at that entry index.
		return clampRead(s.table.TypesBlob(iOffset, size), size), nil
	case ads.IGrpRpcMethodInfo:
		// 0xF012: parameter declarations of one RPC method.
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
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, v)
		return clampRead(b, size), nil
	case ads.IGrpLicensePlatformInfo, ads.IGrpLicenseList:
		return s.licenseRead(iGroup, iOffset, size)
	case ads.IGrpRTime:
		return s.rtimeRead(iOffset, size)
	case ads.IGrpMasterDcStat, ads.IGrpIoDeviceState,
		ads.IGrpEcatCountSlave, ads.IGrpEcatSlaveAddresses,
		ads.IGrpEcatSlaveStateMachine,
		ads.IGrpReserved4020, ads.IGrpReserved4030, ads.IGrpReserved4040,
		ads.IGrpSymTab, ads.IGrpSymName, ads.IGrpSymVal,
		ads.IGrpReservedF010, ads.IGrpReservedF020, ads.IGrpReservedF021,
		ads.IGrpReservedF030, ads.IGrpReservedF031, ads.IGrpReservedF040,
		ads.IGrpReservedF050:
		// Tier C: synthetic services read as zeros.
		return make([]byte, size), nil
	default:
		return nil, symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("read: index group 0x%X", iGroup))
	}
}

// handleWrite serves one CmdWrite request.
func (s *Server) handleWrite(payload []byte) []byte {
	req, err := parseWriteRequest(payload)
	if err != nil {
		return s.resultPayload(ads.ErrorCode(err))
	}
	if req.IGroup == ads.IGrpSymValByName && s.OnWriteBySymbol != nil {
		name, value, err := splitWriteByName(req.Data)
		if err != nil {
			return s.resultPayload(ads.ErrorCode(err))
		}
		if err := s.OnWriteBySymbol(name, value); err != nil && ads.ErrorCode(err) != 0 {
			return s.resultPayload(ads.ErrorCode(err))
		}
		return s.resultPayload(0)
	}
	if req.IGroup != ads.IGrpSymValByName && s.OnWrite != nil {
		if err := s.OnWrite(uint(req.IGroup), uint(req.IOffset), req.Data); err != nil && ads.ErrorCode(err) != 0 {
			return s.resultPayload(ads.ErrorCode(err))
		}
		s.notifyRawChanged()
		return s.resultPayload(0)
	}
	if err := s.write(req.IGroup, req.IOffset, req.Data); err != nil {
		return s.resultPayload(ads.ErrorCode(err))
	}
	s.notifyRawChanged()
	return s.resultPayload(0)
}
func (s *Server) write(iGroup, iOffset uint32, data []byte) error {
	// write applies one write index group.
	// Value writes trigger ONCHA notifications.
	switch iGroup {
	case ads.IGrpSymValByHnd:
		// Resolve and write share one lock hold; the
		// name feeds the ONCHA notification.
		name, err := s.table.setByHandle(iOffset, data)
		if err != nil {
			return err
		}
		s.notifyChanged(name, data)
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
		// bytes (splitWriteByName). The name is already in
		// hand; SetWithOld validates existence + writability.
		name, value, err := splitWriteByName(data)
		if err != nil {
			return err
		}
		if _, err := s.table.SetWithOld(name, value); err != nil {
			return err
		}
		s.notifyChanged(name, value)
		return nil
	case ads.IGrpSysServStartProcess:
		// 500: spawn a host process; gated by
		// SetProcessSpawning.
		return s.startProcess(data)
	case ads.IGrpSysServSetNumProc:
		// 1200: record the shared-core count.
		return s.setNumProc(iOffset, data)
	case ads.IGrpRegHKeyLocalMachine, ads.IGrpRegHKeyCurrentUser,
		ads.IGrpRegHKeyClassesRoot:
		// Registry import: one value per write.
		return s.registry.registryWrite(iGroup, data)
	case ads.IGrpRegDeleteLocalMachine, ads.IGrpRegDeleteCurrentUser,
		ads.IGrpRegDeleteClassesRoot:
		// Registry delete hives; missing keys report 1.
		return s.registry.registryDelete(iGroup, data)
	case ads.IGrpMasterDcStat:
		// dc-diag commands: clear/activate/deactivate.
		return s.dcDiagWrite(iOffset)
	case ads.IGrpReserved4020, ads.IGrpReserved4030, ads.IGrpReserved4040,
		ads.IGrpSymTab, ads.IGrpSymName, ads.IGrpSymVal,
		ads.IGrpReservedF010, ads.IGrpReservedF020, ads.IGrpReservedF021,
		ads.IGrpReservedF030, ads.IGrpReservedF031, ads.IGrpReservedF040,
		ads.IGrpReservedF050:
		// Reserved groups: writes are no-ops.
		return nil
	default:
		return symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("write: index group 0x%X", iGroup))
	}
}

// handleReadState serves CmdReadState.
// The client enforces the exact 8-byte size.
func (s *Server) handleReadState() []byte {
	st := s.State()
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint16(b[4:6], st.AdsState)
	binary.LittleEndian.PutUint16(b[6:8], st.DevState)
	return b
}

// handleWriteControl serves CmdWriteControl.
// Stores the state pair; any values < 20 accepted.
func (s *Server) handleWriteControl(payload []byte) []byte {
	req, err := parseWriteControlRequest(payload)
	if err != nil {
		return s.resultPayload(ads.ErrorCode(err))
	}
	// RECONFIG restarts the device rather than being
	// stored; SysServAccess::Reconfig drives this.
	if req.AdsState == ads.StateReconfig {
		if err := s.Reconfig(req.DevState); err != nil {
			return s.resultPayload(ads.ErrorCode(err))
		}
		s.notifyRawChanged()
		return s.resultPayload(0)
	}
	if err := s.SetState(req.AdsState, req.DevState); err != nil {
		return s.resultPayload(ads.ErrorCode(err))
	}
	s.notifyRawChanged()
	return s.resultPayload(0)
}

// handleReadWrite serves one CmdReadWrite request.
// Failures use the 8-byte read-error shape.
func (s *Server) handleReadWrite(payload []byte) []byte {
	req, err := parseReadWriteRequest(payload)
	if err != nil {
		return s.readErrorPayload(err)
	}
	// Same as handleRead: only extract the name when a hook
	// is set. readWrite() extracts its own copy for lookups.
	var name string
	if s.OnReadWriteBySymbol != nil || s.OnReadWrite != nil {
		name = hookReadWriteName(req.IGroup, req.WriteData)
	}
	if name != "" && s.OnReadWriteBySymbol != nil {
		data, err := s.OnReadWriteBySymbol(name, int(req.ReadSize), req.WriteData)
		if err != nil && ads.ErrorCode(err) != 0 {
			return s.readErrorPayload(err)
		}
		return s.readDataPayload(clampRead(data, req.ReadSize))
	}
	if name == "" && s.OnReadWrite != nil {
		data, err := s.OnReadWrite(uint(req.IGroup), uint(req.IOffset), int(req.ReadSize), req.WriteData)
		if err != nil && ads.ErrorCode(err) != 0 {
			return s.readErrorPayload(err)
		}
		s.notifyRawChanged()
		return s.readDataPayload(clampRead(data, req.ReadSize))
	}
	data, err := s.readWrite(req)
	if err != nil {
		return s.readErrorPayload(err)
	}
	s.notifyRawChanged()
	return s.readDataPayload(data)
}
func (s *Server) readWrite(req ads.ReadWriteRequest) ([]byte, error) {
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
		h := make([]byte, 4)
		binary.LittleEndian.PutUint32(h, sym.Handle)
		return h, nil
	case ads.IGrpSymValByName:
		// 0xF004 read: name as write data, value returned.
		// Read-only here; use the no-copy live view.
		name, err := symbolName(req.WriteData)
		if err != nil {
			return nil, err
		}
		value, err := s.table.valueByName(name)
		if err != nil {
			return nil, err
		}
		return clampRead(value, req.ReadSize), nil
	case ads.IGrpSymInfoByNameEx:
		// 0xF009 read: NUL-terminated name as write
		// data, the symbol entry blob as read data.
		name, err := symbolName(req.WriteData)
		if err != nil {
			return nil, err
		}
		entry, err := s.table.InfoByName(name)
		if err != nil {
			return nil, err
		}
		return clampRead(entry, req.ReadSize), nil
	case ads.IGrpSymValByHnd:
		// Resolve and write share one lock hold; the
		// write publishes before the read returns.
		name, out, err := s.table.readWriteByHandle(req.IOffset, req.WriteData)
		if err != nil {
			return nil, err
		}
		// ONCHA fires on the written value.
		s.notifyChanged(name, out)
		return clampRead(out, req.ReadSize), nil
	case ads.IGrpRpcCall:
		// 0xF011: invoke one RPC method; args in the
		// write data, results in the read data.
		return s.rpcCall(req)
	case ads.IGrpSysServFOpen, ads.IGrpSysServFClose, ads.IGrpSysServFRead,
		ads.IGrpSysServFWrite, ads.IGrpSysServFDelete, ads.IGrpSysServFRename,
		ads.IGrpSysServFFind:
		// SYSTEMSERVICE_F* file service; disabled until
		// SetFileRoot.
		return s.fileService(req)
	case ads.IGrpLicenseName, ads.IGrpLicenseOrderNo:
		return s.licenseNameRead(req.IGroup, req)
	case ads.IGrpRegHKeyLocalMachine, ads.IGrpRegHKeyCurrentUser,
		ads.IGrpRegHKeyClassesRoot:
		// Registry enumeration: values (VTD flag) or
		// child keys (zero flag) in the index offset.
		return s.registry.registryEnumerate(req)
	case ads.IGrpRTime:
		return s.rtimeReadWrite(req)
	case ads.IGrpRouterHardware:
		// Synthetic PCI bus scan: zero devices found.
		return s.pciScanRead(req)
	case ads.IGrpReserved4020, ads.IGrpReserved4030, ads.IGrpReserved4040,
		ads.IGrpSymTab, ads.IGrpSymName, ads.IGrpSymVal,
		ads.IGrpReservedF010, ads.IGrpReservedF020, ads.IGrpReservedF021,
		ads.IGrpReservedF030, ads.IGrpReservedF031, ads.IGrpReservedF040,
		ads.IGrpReservedF050:
		// Reserved groups: reads zeros, writes no-op.
		return make([]byte, req.ReadSize), nil
	default:
		return nil, symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("read/write: index group 0x%X", req.IGroup))
	}
}

// clampRead truncates data to the requested size.
// The client rejects read payloads over that size.
func clampRead(data []byte, size uint32) []byte {
	if uint32(len(data)) > size {
		return data[:size]
	}
	return data
}
