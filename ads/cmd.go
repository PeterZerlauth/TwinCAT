package ads

// Standard ADS service command ids (AdsDef.h: ADSSRVID_*).
const (
	CmdReadDeviceInfo uint16 = 0x01
	CmdRead           uint16 = 0x02
	CmdWrite          uint16 = 0x03
	CmdReadState      uint16 = 0x04
	CmdWriteControl   uint16 = 0x05
	CmdAddDevNote     uint16 = 0x06
	CmdDelDevNote     uint16 = 0x07
	CmdDevNote        uint16 = 0x08
	CmdReadWrite      uint16 = 0x09
)

// Private control-plane cmdIds — NOT part of the standard ADS protocol;
// used only between our client/server and our private router. High range so
// they can never collide with the small standard cmdId space.
const (
	CmdOpenPort     uint16 = 0x8001 // client → router: allocate a client port
	CmdClosePort    uint16 = 0x8002 // client → router: release a client port
	CmdRegisterPort uint16 = 0x8003 // server → router: bind a config port
)

// State flags (AoEHeader.stateFlags).
const (
	StateFlagRequest  uint16 = 0x0004
	StateFlagResponse uint16 = 0x0005
)

// Index groups (AdsDef.h: ADSIGRP_*).
const (
	IGrpSymTab          uint32 = 0xF000
	IGrpSymName         uint32 = 0xF001
	IGrpSymVal          uint32 = 0xF002
	IGrpSymHndByName    uint32 = 0xF003
	IGrpSymValByName    uint32 = 0xF004
	IGrpSymValByHnd     uint32 = 0xF005
	IGrpSymReleaseHnd   uint32 = 0xF006
	IGrpSymInfoByName   uint32 = 0xF007
	IGrpSymVersion      uint32 = 0xF008
	IGrpSymInfoByNameEx uint32 = 0xF009
	IGrpSymDownload     uint32 = 0xF00A
	IGrpSymUpload       uint32 = 0xF00B
	IGrpSymUploadInfo   uint32 = 0xF00C
	// Server-defined RPC index groups (2026-12-22): the vendored AdsLib
	// has no RPC support, so the wire format is our documented convention
	// (like the name-based write 0xF004). IGrpRpcCall rides CmdReadWrite —
	// the input arguments travel in the write buffer and the return value
	// plus OUT parameters in the read buffer, one round-trip, the shape of
	// TwinCAT ADS .NET's InvokeRpcMethod. IGrpRpcMethodInfo rides CmdRead
	// and answers a method's parameter declarations, so the client can
	// encode its arguments (the counterpart of browsing IRpcMethod's
	// parameters in VirtualTree mode).
	IGrpRpcCall        uint32 = 0xF00D
	IGrpRpcMethodInfo  uint32 = 0xF00E
	IGrpSumupRead      uint32 = 0xF080
	IGrpSumupWrite     uint32 = 0xF081
	IGrpSumupReadWrite uint32 = 0xF082
	IGrpSumupReadEx2   uint32 = 0xF084
	IGrpDeviceData     uint32 = 0xF100
	// IGrpSysServState is TwinCAT's SYSTEMSERVICE_SYSSERV_STATE index group
	// (AdsDef.h line 240): the packed 16-byte AdsSysServState struct the
	// SysServAccess client reads to observe the device and RECONFIG-writes
	// to restart it (server/sysserv.go).
	IGrpSysServState uint32 = 240

	// SYSTEMSERVICE_F* index groups (AdsDef.h:485-491): the file service
	// the AdsFile client drives (AdsFile.cpp). All seven ride CmdReadWrite:
	// FOPEN/FDELETE/FRename carry flags in IOffset and the path (or
	// NUL-terminated path pair) in the write data; FREAD/FWrite/FClose
	// address the FOPEN handle in IOffset; FFILEFIND walks a directory one
	// 322-byte TcFileFindData entry per call (ads/adsfile.go).
	IGrpSysServFOpen   uint32 = 120
	IGrpSysServFClose  uint32 = 121
	IGrpSysServFRead   uint32 = 122
	IGrpSysServFWrite  uint32 = 123
	IGrpSysServFDelete uint32 = 131
	IGrpSysServFRename uint32 = 132
	IGrpSysServFFind   uint32 = 133

	// SYSTEMSERVICE_STARTPROCESS and SYSTEMSERVICE_SETNUMPROC (AdsDef.h:
	// 493-494), the two remaining system-service groups. Both ride CmdWrite
	// — AdsDevice::WriteReqEx → AdsSyncWriteReqEx sends AoEHeader::WRITE
	// (main.cpp RunStartProcess; RTimeAccess.cpp SetSharedCores) — so the
	// request is the 12-byte AoERequestHeader plus write data and the answer
	// is just {Result}. STARTPROCESS carries the process spec in the write
	// data (StartProcessRequest, ads/startprocess.go) and packs the --hidden
	// option into IOffset bit 16; SETNUMPROC carries a 4-byte little-endian
	// shared-core count at IOffset 0.
	IGrpSysServStartProcess uint32 = 500
	IGrpSysServSetNumProc   uint32 = 1200
)

// Transmission modes for device notifications (AdsDef.h: ADSTRANSMODE).
const (
	TransNoTrans     uint32 = 0
	TransClientCycle uint32 = 1
	TransClientOnCha uint32 = 2
	TransServerCycle uint32 = 3
	TransServerOnCha uint32 = 4
)

// Device data offsets within index group IGrpDeviceData.
const (
	DevDataAdsState uint32 = 0x0
	DevDataDevState uint32 = 0x2
)

// ADS device states (AdsDef.h: enum ADSSTATE).
const (
	StateInvalid  = uint16(0)
	StateIdle     = uint16(1)
	StateReset    = uint16(2)
	StateInit     = uint16(3)
	StateStart    = uint16(4)
	StateRun      = uint16(5)
	StateStop     = uint16(6)
	StateSaveCfg  = uint16(7)
	StateLoadCfg  = uint16(8)
	StateError    = uint16(11)
	StateShutdown = uint16(12)
	StateSuspend  = uint16(13)
	StateResume   = uint16(14)
	StateConfig   = uint16(15)
	StateReconfig = uint16(16)
)

// Symbol entry flags (AdsDef.h: ADSSYMBOLFLAG_*).
const (
	SymFlagPersistent    = uint32(1 << 0)
	SymFlagBitValue      = uint32(1 << 1)
	SymFlagReferenceTo   = uint32(1 << 2)
	SymFlagTypeGuid      = uint32(1 << 3)
	SymFlagTcComIfacePtr = uint32(1 << 4)
	SymFlagReadOnly      = uint32(1 << 5)
)
