# PLC ADS Client Test Results

- **Date:** 2026-12-29 00:13:27
- **AMS Net ID:** `127.0.0.1.1.1`
- **ADS Port:** `851`
- **Library:** `github.com/PeterZerlauth/TwinCAT`

> **Note:** This suite writes to `MAIN.byByte`, `MAIN.arrDint`, `MAIN.stTest`,
> `MAIN.sText`, `MAIN.sWText`, `MAIN.byWord`, `MAIN.rReal`, `MAIN.bBool`
> and calls methods on `MAIN.fbRpc`.
> Attribute checks expect `plc/MAIN.TcPOU` imported
> into the project and built.
> Run it only against a PLC where these writes are safe.

## Test Results

[PASS] Connect to PLC

### ADS and Device State

[PASS] Read ADS/device state
- ADS State: 5
- Device State: 0

### PLC Symbols

[PASS] List PLC symbols
| Symbol | Value | Attributes |
|---|---|---|
[PASS] Read symbol Global_Version.stLibVersion_Tc2_Standard
| `Global_Version.stLibVersion_Tc2_Standard` | `[3 0 4 0 7 0 0 0 1 0 0 0 51 46 52 46 55 46 48 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol Global_Version.stLibVersion_Tc2_System
| `Global_Version.stLibVersion_Tc2_System` | `[3 0 10 0 2 0 0 0 1 0 0 0 51 46 49 48 46 50 46 48 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol Global_Version.stLibVersion_Tc3_Module
| `Global_Version.stLibVersion_Tc3_Module` | `[3 0 4 0 7 0 0 0 1 0 0 0 51 46 52 46 55 46 48 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol LREAL_CONST.DEFAULT
| `LREAL_CONST.DEFAULT` | `[16 1 250 222 0 0 248 127]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.DEFAULT_NEGATIVE
| `LREAL_CONST.DEFAULT_NEGATIVE` | `[17 1 250 222 0 0 248 127]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.IGNORE
| `LREAL_CONST.IGNORE` | `[16 94 190 16 0 0 248 127]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.INFINITY
| `LREAL_CONST.INFINITY` | `[0 0 0 0 0 0 240 127]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.INFINITY_NEGATIVE
| `LREAL_CONST.INFINITY_NEGATIVE` | `[0 0 0 0 0 0 240 255]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.INVALID
| `LREAL_CONST.INVALID` | `[208 17 202 28 0 0 248 127]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.MAXIMUM
| `LREAL_CONST.MAXIMUM` | `[255 255 255 255 0 0 248 127]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.MAXIMUM_NEGATIVE
| `LREAL_CONST.MAXIMUM_NEGATIVE` | `[254 255 255 255 0 0 248 127]` | const_runtime_replaced:  |
[PASS] Read symbol LREAL_CONST.NAN
| `LREAL_CONST.NAN` | `[0 0 0 0 0 0 248 255]` | const_runtime_replaced:  |
[PASS] Read symbol MAIN.arrDint
| `MAIN.arrDint` | `[100 0 0 0 200 0 0 0 44 1 0 0 144 1 0 0]` |  |
[PASS] Read symbol MAIN.bBool
| `MAIN.bBool` | `[1]` |  |
[PASS] Read symbol MAIN.byByte
| `MAIN.byByte` | `[44]` |  |
[PASS] Read symbol MAIN.byWord
| `MAIN.byWord` | `[210 4]` |  |
[PASS] Read symbol MAIN.fbRpc
| `MAIN.fbRpc` | `[168 240 5 7 135 198 255 255 1 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol MAIN.rReal
| `MAIN.rReal` | `[0 0 96 64]` |  |
[PASS] Read symbol MAIN.sText
| `MAIN.sText` | `[103 101 110 101 114 105 99 32 65 80 73 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol MAIN.stTest
| `MAIN.stTest` | `[7 0 0 0 1 0 0 0 0 0 32 64]` | OPC.UA.DA: 1 |
[PASS] Read symbol MAIN.sWText
| `MAIN.sWText` | `[119 0 105 0 100 0 101 0 32 0 116 0 101 0 120 0 116 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerActive
| `TwinCAT_PreventOnlineChangeGvl.PlcProfilerActive` | `[0]` |  |
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerConfigChecksum
| `TwinCAT_PreventOnlineChangeGvl.PlcProfilerConfigChecksum` | `[0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.WriteLineIDs
| `TwinCAT_PreventOnlineChangeGvl.WriteLineIDs` | `[0]` |  |
[PASS] Read symbol TwinCAT_SystemInfoVarList.__PlcTask
| `TwinCAT_SystemInfoVarList.__PlcTask` | `[2 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` | TcContextName: PlcTask |
[PASS] Read symbol TwinCAT_SystemInfoVarList._AppInfo
| `TwinCAT_SystemInfoVarList._AppInfo` | `[0 32 80 8 1 0 0 0 0 0 0 0 0 0 0 0 83 3 1 0 154 237 50 107 0 0 0 0 1 1 0 0 16 63 214 11 135 198 255 255 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 80 111 114 116 95 56 53 49 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 85 110 116 105 116 108 101 100 49 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskInfo
| `TwinCAT_SystemInfoVarList._TaskInfo` | `[1 32 80 8 160 134 1 0 20 0 94 1 123 73 5 0 192 124 174 10 14 65 210 11 8 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 85 110 116 105 116 108 101 100 49 95 80 108 99 84 97 115 107 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |  |
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskOid_PlcTask
| `TwinCAT_SystemInfoVarList._TaskOid_PlcTask` | `[48 0 1 2]` |  |
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskPouOid_PlcTask
| `TwinCAT_SystemInfoVarList._TaskPouOid_PlcTask` | `[1 32 80 8]` |  |

Total symbols: 29 (11 with attributes)

### Symbol Attributes

- `LREAL_CONST.DEFAULT` — const_runtime_replaced: 
- `LREAL_CONST.DEFAULT_NEGATIVE` — const_runtime_replaced: 
- `LREAL_CONST.IGNORE` — const_runtime_replaced: 
- `LREAL_CONST.INFINITY` — const_runtime_replaced: 
- `LREAL_CONST.INFINITY_NEGATIVE` — const_runtime_replaced: 
- `LREAL_CONST.INVALID` — const_runtime_replaced: 
- `LREAL_CONST.MAXIMUM` — const_runtime_replaced: 
- `LREAL_CONST.MAXIMUM_NEGATIVE` — const_runtime_replaced: 
- `LREAL_CONST.NAN` — const_runtime_replaced: 
- `MAIN.stTest` — OPC.UA.DA: 1
- `TwinCAT_SystemInfoVarList.__PlcTask` — TcContextName: PlcTask
[PASS] Symbol upload carries attributes
- Total: 11 (TcContextName: 1, const_runtime_replaced: 9)
[PASS] OPC.UA.DA attribute round-trips

### Device Information

[PASS] Read device information
- Device: Plc30 App
- Version: 3.1.2144

### Symbol Information

[PASS] Read symbol information MAIN.byByte
- Name: MAIN.byByte
- Type: BYTE
- Size: 1

### Typed Symbol Read/Write

[PASS] ReadAny MAIN.byByte
- Initial value: 44
[PASS] WriteAny 42 to MAIN.byByte
[PASS] ReadAny after WriteAny
- Read-back value: 42
[PASS] Verify typed write value is 42

### ADS Data Types

[PASS] Read supported data types
- Supported data types: [3 4 5 17 18 19 30 31 33 65]
- Number of data types: 10

### PLC Data Types

[PASS] List PLC data types
- `_Implicit_Jitter_Distribution` (, 6 bytes, offset 0, base 0x41, flags 0x1081)
  - `wRangeMax` (WORD, 2 bytes, offset 0, base 0x12, flags 0x82)
  - `wCountJitterNeg` (WORD, 2 bytes, offset 2, base 0x12, flags 0x82)
  - `wCountJitterPos` (WORD, 2 bytes, offset 4, base 0x12, flags 0x82)
  - attribute `signature_flag: 256`
  - attribute `hide: `
- `_Implicit_KindOfTask` (INT, 2 bytes, offset 0, base 0x2, flags 0x3081)
  - attribute `signature_flag: 256`
  - attribute `hide: `
  - attribute `generate_implicit_init_function: `
  - enum value `_implicit_cyclic` = [0 0]
  - enum value `_implicit_event` = [1 0]
  - enum value `_implicit_external` = [2 0]
  - enum value `_implicit_freewheeling` = [3 0]
- `_Implicit_Task_Info` (, 112 bytes, offset 0, base 0x41, flags 0x8801081)
  - `dwVersion` (DWORD, 4 bytes, offset 0, base 0x13, flags 0x82)
  - `pszName` (POINTER TO STRING(80), 8 bytes, offset 8, base 0x1E, flags 0x8880082)
  - `nPriority` (INT, 2 bytes, offset 16, base 0x2, flags 0x82)
  - `KindOf` (_Implicit_KindOfTask, 2 bytes, offset 18, base 0x2, flags 0x82)
  - `bWatchdog` (BOOL, 1 bytes, offset 20, base 0x21, flags 0x82)
  - `bProfilingTask` (BOOL, 1 bytes, offset 21, base 0x21, flags 0x82)
  - `dwEventFunctionPointer` (POINTER TO BYTE, 8 bytes, offset 24, base 0x11, flags 0x8880082)
  - `pszExternalEvent` (POINTER TO STRING(80), 8 bytes, offset 32, base 0x1E, flags 0x8880082)
  - `dwTaskEntryFunctionPointer` (POINTER TO BYTE, 8 bytes, offset 40, base 0x11, flags 0x8880082)
  - `dwWatchdogSensitivity` (DWORD, 4 bytes, offset 48, base 0x13, flags 0x82)
  - `dwInterval` (DWORD, 4 bytes, offset 52, base 0x13, flags 0x82)
  - `dwWatchdogTime` (DWORD, 4 bytes, offset 56, base 0x13, flags 0x82)
  - `dwLastCycleTime` (DWORD, 4 bytes, offset 60, base 0x13, flags 0x82)
  - `dwAverageCycleTime` (DWORD, 4 bytes, offset 64, base 0x13, flags 0x82)
  - `dwMaxCycleTime` (DWORD, 4 bytes, offset 68, base 0x13, flags 0x82)
  - `dwMinCycleTime` (DWORD, 4 bytes, offset 72, base 0x13, flags 0x82)
  - `diJitter` (DINT, 4 bytes, offset 76, base 0x3, flags 0x82)
  - `diJitterMin` (DINT, 4 bytes, offset 80, base 0x3, flags 0x82)
  - `diJitterMax` (DINT, 4 bytes, offset 84, base 0x3, flags 0x82)
  - `dwCycleCount` (DWORD, 4 bytes, offset 88, base 0x13, flags 0x82)
  - `wTaskStatus` (WORD, 2 bytes, offset 92, base 0x12, flags 0x82)
  - `wNumOfJitterDistributions` (WORD, 2 bytes, offset 94, base 0x12, flags 0x82)
  - `pJitterDistribution` (POINTER TO _Implicit_Jitter_Distribution, 8 bytes, offset 96, base 0x41, flags 0x8880082)
  - `bWithinSPSTimeSlicing` (BOOL, 1 bytes, offset 104, base 0x21, flags 0x82)
  - `byDummy` (BYTE, 1 bytes, offset 105, base 0x11, flags 0x82)
  - `bShouldBlock` (BOOL, 1 bytes, offset 106, base 0x21, flags 0x82)
  - `bActive` (BOOL, 1 bytes, offset 107, base 0x21, flags 0x82)
  - `dwIECCycleCount` (DWORD, 4 bytes, offset 108, base 0x13, flags 0x82)
  - attribute `signature_flag: 256`
  - attribute `hide: `
- `AMSADDR` (, 8 bytes, offset 0, base 0x41, flags 0x81)
  - `netId` (AMSNETID, 6 bytes, offset 0, base 0x11, flags 0x82)
  - `port` (WORD, 2 bytes, offset 6, base 0x12, flags 0x82)
- `AMSNETID` (BYTE, 6 bytes, offset 0, base 0x11, flags 0x81)
  - array [0..5], 6 elements
- `ARRAY [0..3] OF DINT` (DINT, 16 bytes, offset 0, base 0x3, flags 0x81)
  - array [0..3], 4 elements
- `ARRAY [0..5] OF BYTE` (BYTE, 6 bytes, offset 0, base 0x11, flags 0x81)
  - array [0..5], 6 elements
- `ARRAY [0..7] OF BYTE` (BYTE, 8 bytes, offset 0, base 0x11, flags 0x81)
  - array [0..7], 8 elements
- `ARRAY [1..1] OF PlcTaskSystemInfo` (PlcTaskSystemInfo, 128 bytes, offset 0, base 0x41, flags 0x81)
  - array [1..1], 1 elements
- `BOOL` (BYTE, 1 bytes, offset 0, base 0x21, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: 1`
- `BYTE` (, 1 bytes, offset 0, base 0x11, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: #xff`
- `CLSID` (GUID, 16 bytes, offset 0, base 0x41, flags 0x81)
- `DINT` (, 4 bytes, offset 0, base 0x3, flags 0x1081)
  - attribute `DisplayMinValue: #x80000000`
  - attribute `DisplayMaxValue: #x7fffffff`
- `DT` (, 4 bytes, offset 0, base 0x13, flags 0x81)
- `DWORD` (, 4 bytes, offset 0, base 0x13, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: #xffffffff`
- `EPlcPersistentStatus` (USINT, 1 bytes, offset 0, base 0x11, flags 0x2081)
  - enum value `PS_None` = [0]
  - enum value `PS_All` = [1]
  - enum value `PS_Partial` = [2]
- `FB_RealtcRpc` (, 16 bytes, offset 0, base 0x41, flags 0x1881)
  - `nCalls` (DINT, 4 bytes, offset 8, base 0x3, flags 0x82)
  - attribute `PouType: FunctionBlock`
- `GUID` (, 16 bytes, offset 0, base 0x41, flags 0x81)
  - `Data1` (DWORD, 4 bytes, offset 0, base 0x13, flags 0x82)
  - `Data2` (WORD, 2 bytes, offset 4, base 0x12, flags 0x82)
  - `Data3` (WORD, 2 bytes, offset 6, base 0x12, flags 0x82)
  - `Data4` (ARRAY [0..7] OF BYTE, 8 bytes, offset 8, base 0x11, flags 0x82)
- `HRESULT` (DINT, 4 bytes, offset 0, base 0x41, flags 0x81)
- `IID` (GUID, 16 bytes, offset 0, base 0x41, flags 0x81)
- `INT` (, 2 bytes, offset 0, base 0x2, flags 0x1081)
  - attribute `DisplayMinValue: #x8000`
  - attribute `DisplayMaxValue: #x7fff`
- `ITcBaseClassFactory` (, 8 bytes, offset 0, base 0x41, flags 0x801081)
  - attribute `TcExtends: ITcUnknown`
- `ITComObjCon` (, 8 bytes, offset 0, base 0x41, flags 0x801081)
  - attribute `TcExtends: ITcUnknown`
- `ITComObjectServer` (, 8 bytes, offset 0, base 0x41, flags 0x801081)
  - attribute `TcExtends: ITcUnknown`
- `ITComObjInd` (, 8 bytes, offset 0, base 0x41, flags 0x801081)
  - attribute `TcExtends: ITcUnknown`
- `ITComObjRes` (, 8 bytes, offset 0, base 0x41, flags 0x801081)
  - attribute `TcExtends: ITcUnknown`
- `ITcUnknown` (, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `LINT` (, 8 bytes, offset 0, base 0x14, flags 0x1081)
  - attribute `DisplayMinValue: #x8000000000000000`
  - attribute `DisplayMaxValue: #x7fffffffffffffff`
- `LREAL` (, 8 bytes, offset 0, base 0x5, flags 0x1081)
  - attribute `DisplayMinValue: -10000`
  - attribute `DisplayMaxValue: 10000`
- `LREAL_CONST` (, 0 bytes, offset 0, base 0x41, flags 0x1081)
  - `DEFAULT` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `IGNORE` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `INVALID` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `MAXIMUM` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `DEFAULT_NEGATIVE` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `MAXIMUM_NEGATIVE` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `NAN` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `INFINITY` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - `INFINITY_NEGATIVE` (LREAL, 8 bytes, offset 4294967295, base 0x5, flags 0x21082)
    - attribute `const_runtime_replaced: `
  - attribute `qualified_only: `
  - attribute `suppress_warning: 228`
  - attribute `global_init_slot: 40000`
- `MAIN` (, 0 bytes, offset 0, base 0x41, flags 0x81)
  - `byByte` (BYTE, 1 bytes, offset 4294967295, base 0x11, flags 0x20082)
  - `bBool` (BOOL, 1 bytes, offset 4294967295, base 0x21, flags 0x20082)
  - `byWord` (WORD, 2 bytes, offset 4294967295, base 0x12, flags 0x20082)
  - `rReal` (REAL, 4 bytes, offset 4294967295, base 0x4, flags 0x20082)
  - `arrDint` (ARRAY [0..3] OF DINT, 16 bytes, offset 4294967295, base 0x3, flags 0x20082)
  - `stTest` (ST_RealtcTest, 12 bytes, offset 4294967295, base 0x41, flags 0x20082)
  - `sText` (STRING(31), 32 bytes, offset 4294967295, base 0x1E, flags 0x20082)
  - `sWText` (WSTRING(15), 32 bytes, offset 4294967295, base 0x1F, flags 0x20082)
  - `fbRpc` (FB_RealtcRpc, 16 bytes, offset 4294967295, base 0x41, flags 0x20082)
- `OTCID` (UDINT, 4 bytes, offset 0, base 0x13, flags 0x1081)
  - attribute `OTCID: `
- `PlcAppSystemInfo` (, 256 bytes, offset 0, base 0x41, flags 0x800481)
  - `ObjId` (OTCID, 4 bytes, offset 0, base 0x13, flags 0x82)
  - `TaskCnt` (UDINT, 4 bytes, offset 4, base 0x13, flags 0x82)
  - `OnlineChangeCnt` (UDINT, 4 bytes, offset 8, base 0x13, flags 0x82)
  - `Flags` (DWORD, 4 bytes, offset 12, base 0x13, flags 0x82)
  - `AdsPort` (UINT, 2 bytes, offset 16, base 0x12, flags 0x82)
  - `BootDataLoaded` (BOOL, 1 bytes, offset 18, base 0x21, flags 0x82)
  - `OldBootData` (BOOL, 1 bytes, offset 19, base 0x21, flags 0x82)
  - `AppTimestamp` (DT, 4 bytes, offset 20, base 0x13, flags 0x82)
  - `KeepOutputsOnBP` (BOOL, 1 bytes, offset 24, base 0x21, flags 0x82)
  - `ShutdownInProgress` (BOOL, 1 bytes, offset 25, base 0x21, flags 0x82)
  - `LicensesPending` (BOOL, 1 bytes, offset 26, base 0x21, flags 0x82)
  - `BSODOccured` (BOOL, 1 bytes, offset 27, base 0x21, flags 0x82)
  - `LoggedIn` (BOOL, 1 bytes, offset 28, base 0x21, flags 0x82)
  - `PersistentStatus` (EPlcPersistentStatus, 1 bytes, offset 29, base 0x11, flags 0x82)
  - `ActivePlcForces` (BOOL, 1 bytes, offset 30, base 0x21, flags 0x82)
  - `ActiveIoForces` (BOOL, 1 bytes, offset 31, base 0x21, flags 0x82)
  - `TComSrvPtr` (ITComObjectServer, 8 bytes, offset 32, base 0x41, flags 0x88048A)
  - `AppName` (STRING(63), 64 bytes, offset 64, base 0x1E, flags 0x82)
  - `ProjectName` (STRING(63), 64 bytes, offset 128, base 0x1E, flags 0x82)
- `PlcTaskSystemInfo` (, 128 bytes, offset 0, base 0x41, flags 0x81)
  - `ObjId` (OTCID, 4 bytes, offset 0, base 0x13, flags 0x82)
  - `CycleTime` (UDINT, 4 bytes, offset 4, base 0x13, flags 0x82)
  - `Priority` (UINT, 2 bytes, offset 8, base 0x12, flags 0x82)
  - `AdsPort` (UINT, 2 bytes, offset 10, base 0x12, flags 0x82)
  - `CycleCount` (UDINT, 4 bytes, offset 12, base 0x13, flags 0x82)
  - `DcTaskTime` (LINT, 8 bytes, offset 16, base 0x14, flags 0x82)
  - `LastExecTime` (UDINT, 4 bytes, offset 24, base 0x13, flags 0x82)
  - `FirstCycle` (BOOL, 1 bytes, offset 28, base 0x21, flags 0x82)
  - `CycleTimeExceeded` (BOOL, 1 bytes, offset 29, base 0x21, flags 0x82)
  - `InCallAfterOutputUpdate` (BOOL, 1 bytes, offset 30, base 0x21, flags 0x82)
  - `RTViolation` (BOOL, 1 bytes, offset 31, base 0x21, flags 0x82)
  - `TaskName` (STRING(63), 64 bytes, offset 64, base 0x1E, flags 0x82)
- `POINTER TO _Implicit_Jitter_Distribution` (_Implicit_Jitter_Distribution, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `POINTER TO BYTE` (BYTE, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `POINTER TO PVOID` (PVOID, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `POINTER TO SINT` (SINT, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `POINTER TO STRING(80)` (STRING(80), 8 bytes, offset 0, base 0x41, flags 0x800081)
- `PVOID` (UXINT, 8 bytes, offset 0, base 0x41, flags 0x81)
- `REAL` (, 4 bytes, offset 0, base 0x4, flags 0x1081)
  - attribute `DisplayMinValue: -10000`
  - attribute `DisplayMaxValue: 10000`
- `REFERENCE TO AMSADDR` (AMSADDR, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO CLSID` (CLSID, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO DINT` (DINT, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO IID` (IID, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO ITComObjCon` (ITComObjCon, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO ITComObjInd` (ITComObjInd, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO PVOID` (PVOID, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO UDINT` (UDINT, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `REFERENCE TO WORD` (WORD, 8 bytes, offset 0, base 0x41, flags 0x800081)
- `SINT` (, 1 bytes, offset 0, base 0x10, flags 0x1081)
  - attribute `DisplayMinValue: #x80`
  - attribute `DisplayMaxValue: #x7f`
- `ST_LibVersion` (, 36 bytes, offset 0, base 0x41, flags 0x81)
  - `iMajor` (UINT, 2 bytes, offset 0, base 0x12, flags 0x82)
  - `iMinor` (UINT, 2 bytes, offset 2, base 0x12, flags 0x82)
  - `iBuild` (UINT, 2 bytes, offset 4, base 0x12, flags 0x82)
  - `iRevision` (UINT, 2 bytes, offset 6, base 0x12, flags 0x82)
  - `nFlags` (DWORD, 4 bytes, offset 8, base 0x13, flags 0x82)
  - `sVersion` (STRING(23), 24 bytes, offset 12, base 0x1E, flags 0x82)
- `ST_RealtcTest` (, 12 bytes, offset 0, base 0x41, flags 0x81)
  - `Counter` (DINT, 4 bytes, offset 0, base 0x3, flags 0x82)
  - `Flag` (BOOL, 1 bytes, offset 4, base 0x21, flags 0x82)
  - `Scale` (REAL, 4 bytes, offset 8, base 0x4, flags 0x82)
- `STRING(23)` (, 24 bytes, offset 0, base 0x1E, flags 0x81)
- `STRING(31)` (, 32 bytes, offset 0, base 0x1E, flags 0x81)
- `STRING(63)` (, 64 bytes, offset 0, base 0x1E, flags 0x81)
- `STRING(64)` (, 65 bytes, offset 0, base 0x1E, flags 0x81)
- `STRING(80)` (, 81 bytes, offset 0, base 0x1E, flags 0x81)
- `TwinCAT_PreventOnlineChangeGvl` (, 0 bytes, offset 0, base 0x41, flags 0x1081)
  - `WriteLineIDs` (BOOL, 1 bytes, offset 4294967295, base 0x21, flags 0x20082)
  - `PlcProfilerActive` (BOOL, 1 bytes, offset 4294967295, base 0x21, flags 0x20082)
  - `PlcProfilerConfigChecksum` (STRING(64), 65 bytes, offset 4294967295, base 0x1E, flags 0x20082)
  - attribute `linkalways: `
- `UDINT` (, 4 bytes, offset 0, base 0x13, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: #xffffffff`
- `UINT` (, 2 bytes, offset 0, base 0x12, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: #xffff`
- `USINT` (, 1 bytes, offset 0, base 0x11, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: #xff`
- `UXINT` (, 8 bytes, offset 0, base 0x41, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: #xffffffff`
  - attribute `DisplayMinValueX64: 0`
  - attribute `DisplayMaxValueX64: #xffffffffffffffff`
- `WORD` (, 2 bytes, offset 0, base 0x12, flags 0x1081)
  - attribute `DisplayMinValue: 0`
  - attribute `DisplayMaxValue: #xffff`
- `WSTRING(15)` (, 32 bytes, offset 0, base 0x1F, flags 0x81)

Total data types: 65

### Array Read/Write

[PASS] WriteArray MAIN.arrDint
[PASS] ReadArray after WriteArray
- Array values: [100 200 300 400]
[PASS] Verify array values

### Handle-Based Read/Write

[PASS] CreateHandle MAIN.byByte
- Handle: 1090519054
[PASS] ReadByHandle MAIN.byByte
- Raw value: [42]
[PASS] WriteByHandle 43
[PASS] ReadByHandle after WriteByHandle
- Read-back bytes: [43]
[PASS] Verify handle write value is 43

### Atomic Handle Resolution

- TC3 serves atomic RW on 0xF003 (name to handle); value RW on 0xF005 stays separate.
[PASS] ReadWrite 0xF003 for MAIN.byWord handle
- Handle from atomic RW: 1090519055
[PASS] DeleteHandle atomic handle

### Name-Based Raw Read/Write

[PASS] ReadByName MAIN.byByte
- Raw value: [43]
[PASS] WriteByName 44
[PASS] ReadByName after WriteByName
- Read-back bytes: [44]
[PASS] Verify name write value is 44

### String Read/Write

[PASS] WriteAny MAIN.sText
[PASS] ReadAny MAIN.sText
- MAIN.sText read-back: "hello PLC"
[PASS] Verify MAIN.sText value
[PASS] WriteAny MAIN.sWText
[PASS] ReadAny MAIN.sWText
- MAIN.sWText read-back: "wide text"
[PASS] Verify MAIN.sWText value
[PASS] WriteValue[string] MAIN.sText
[PASS] ReadValue[string] after WriteValue
- ReadValue: "generic API"
[PASS] Verify ReadValue[string] value

### Struct Read/Write

[PASS] WriteStruct MAIN.stTest
[PASS] ReadStruct after WriteStruct
- Struct values: [7 true 2.5]
[PASS] Verify struct values

### PLC Method Calls

[PASS] InvokeRpcMethod NoOp
[PASS] ReadAny MAIN.fbRpc.nCalls
- nCalls after NoOp: 2
[PASS] Verify nCalls is non-zero
[PASS] InvokeRpcMethod Add(20, 22)
- Add(20, 22) = 42
[PASS] Verify Add returns 42

### Remaining Variables

[PASS] WriteAny MAIN.byWord
[PASS] ReadAny MAIN.byWord
- MAIN.byWord read-back: 1234
[PASS] Verify MAIN.byWord value
[PASS] WriteAny MAIN.rReal
[PASS] ReadAny MAIN.rReal
- MAIN.rReal read-back: 3.5
[PASS] Verify MAIN.rReal value
[PASS] WriteAny MAIN.bBool
[PASS] ReadAny MAIN.bBool
- MAIN.bBool read-back: true
[PASS] Verify MAIN.bBool value
[PASS] DeleteHandle MAIN.byByte

### ADS Notifications

[PASS] AddNotification MAIN.byByte
- Notification handle: 2
[PASS] Receive ADS notification sample
- Timestamp: 2026-12-29 00:13:28.171 +0100 CET
- Handle: 2
- Value: [44]
[PASS] DeleteNotification

### ADS Control

[PASS] WriteControl using current state

## Overall Result

Overall status: PASS

Test completed at: 2026-12-29 00:13:27
