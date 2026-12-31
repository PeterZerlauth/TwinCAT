package ads

// Standard ADS command ids (AdsDef.h: ADSSRVID_*).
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

// Private control-plane cmdIds, not standard ADS.
// high-range so they cannot clash with standard ids.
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
	IGrpSymDownload2    uint32 = 0xF00D // SYM_DOWNLOAD2 (TC3)
	IGrpSymDTUpload     uint32 = 0xF00E // data type blob (TC3)
	IGrpSymUploadInfo2  uint32 = 0xF00F // upload info v2/v3 (TC3)
	// Server-defined RPC index groups (no AdsLib support;
	// wire format is our own convention). Moved off the TC3
	// 0xF00D/0xF00E groups so those serve real ADS protocol.
	IGrpRpcCall        uint32 = 0xF011
	IGrpRpcMethodInfo  uint32 = 0xF012
	IGrpSumupRead      uint32 = 0xF080
	IGrpSumupWrite     uint32 = 0xF081
	IGrpSumupReadWrite uint32 = 0xF082
	IGrpSumupReadEx2   uint32 = 0xF084
	IGrpDeviceData     uint32 = 0xF100
	// IGrpSysServState: TwinCAT's packed 16-byte device
	// state struct; read to observe, write to restart.
	IGrpSysServState uint32 = 240

	// SYSTEMSERVICE_F* file-service groups (AdsDef.h).
	// The AdsFile client drives them via CmdReadWrite.
	IGrpSysServFOpen   uint32 = 120
	IGrpSysServFClose  uint32 = 121
	IGrpSysServFRead   uint32 = 122
	IGrpSysServFWrite  uint32 = 123
	IGrpSysServFDelete uint32 = 131
	IGrpSysServFRename uint32 = 132
	IGrpSysServFFind   uint32 = 133

	// SYSTEMSERVICE_STARTPROCESS and SETNUMPROC groups.
	// They ride CmdWrite; see ads/startprocess.go.
	IGrpSysServStartProcess uint32 = 500
	IGrpSysServSetNumProc   uint32 = 1200

	// TwinCAT license service groups (LicenseAccess).
	IGrpLicensePlatformInfo uint32 = 0x01010004
	IGrpLicenseList         uint32 = 0x01010006
	IGrpLicenseName         uint32 = 0x0101000C
	IGrpLicenseOrderNo      uint32 = 0x0101000D

	// Registry hive groups (RegistryAccess.h); the
	// delete hives remove the key they name.
	IGrpRegHKeyLocalMachine   uint32 = 200
	IGrpRegHKeyCurrentUser    uint32 = 201
	IGrpRegHKeyClassesRoot    uint32 = 202
	IGrpRegDeleteLocalMachine uint32 = 206
	IGrpRegDeleteCurrentUser  uint32 = 207
	IGrpRegDeleteClassesRoot  uint32 = 208

	// Registry enumeration flags in the index offset:
	// the mask selects keys (0) or values (0xC..).
	RegFlagEnumValueMask uint32 = 0xC0000000
	RegFlagEnumKeys      uint32 = 0x00000000
	RegFlagEnumValueVTD  uint32 = 0xC0000000

	// RTime CPU settings/latency ride index group 1
	// (ADSSRVID_READDEVICEINFO reused as iGroup).
	IGrpRTime            uint32 = 0x01
	RTimeOffLatencyRead  uint32 = 0x02
	RTimeOffLatencyReset uint32 = 0x0b
	RTimeOffCpuSettings  uint32 = 0x0d

	// DC timing stat group (MasterDcStatAccess): dc-diag
	// commands write, print reads a 96-byte stat table.
	IGrpMasterDcStat uint32 = 0x2f

	// dc-diag command offsets within IGrpMasterDcStat.
	DcStatOffClear      uint32 = 0
	DcStatOffActivate   uint32 = 1
	DcStatOffDeactivate uint32 = 2

	// Router hardware access (RouterAccess): pciscan
	// searches the PCI bus via READ_WRITE at offset 0x3.
	IGrpRouterHardware    uint32 = 0x5
	RouterOffSearchPciBus uint32 = 0x3

	// EtherCAT device groups (ECatAccess): 0x5000 reads
	// master counts/ids, 0x6..0x9 enumerate the slaves.
	IGrpIoDeviceState         uint32 = 0x5000
	IoDevOffReadIds           uint32 = 0x1
	IoDevOffReadCount         uint32 = 0x2
	IoDevOffReadNetId         uint32 = 0x5
	IoDevOffReadDevType       uint32 = 0x7
	IGrpEcatCountSlave        uint32 = 0x6
	IGrpEcatSlaveAddresses    uint32 = 0x7
	IGrpEcatSlaveStateMachine uint32 = 0x9

	// Reserved TwinCAT index groups served as synthetic
	// empty I/O: reads return zeros, writes are no-ops.
	// 0xF000..0xF002 keep the symbol-table names above.
	IGrpReserved4020 uint32 = 0x4020 // PLC memory bits (%M)
	IGrpReserved4030 uint32 = 0x4030
	IGrpReserved4040 uint32 = 0x4040 // PLC memory image
	IGrpReservedF010 uint32 = 0xF010
	IGrpReservedF020 uint32 = 0xF020 // input process image
	IGrpReservedF021 uint32 = 0xF021
	IGrpReservedF030 uint32 = 0xF030 // output process image
	IGrpReservedF031 uint32 = 0xF031
	IGrpReservedF040 uint32 = 0xF040
	IGrpReservedF050 uint32 = 0xF050
)

// TransMode is a notification transmission mode.
type TransMode uint32

// Device notification transmission modes (AdsDef.h).
const (
	TransNoTrans     TransMode = 0
	TransClientCycle TransMode = 1
	TransClientOnCha TransMode = 2
	TransServerCycle TransMode = 3
	TransServerOnCha TransMode = 4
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
