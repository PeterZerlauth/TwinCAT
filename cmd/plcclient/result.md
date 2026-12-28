# PLC ADS Client Test Results

- **Date:** 2026-12-28 21:14:46
- **AMS Net ID:** `127.0.0.1.1.1`
- **ADS Port:** `851`
- **Library:** `github.com/PeterZerlauth/TwinCAT`

> **Note:** This test suite writes to `MAIN.byByte` and `MAIN.arrDint`.
> Run it only against a PLC where these writes are safe.

## Test Results

[PASS] Connect to PLC

### ADS and Device State

[PASS] Read ADS/device state
- ADS State: 5
- Device State: 0

### PLC Symbols

[PASS] List PLC symbols
| Symbol | Value |
|---|---|
[PASS] Read symbol Global_Version.stLibVersion_Tc2_Standard
| `Global_Version.stLibVersion_Tc2_Standard` | `[3 0 4 0 7 0 0 0 1 0 0 0 51 46 52 46 55 46 48 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol Global_Version.stLibVersion_Tc2_System
| `Global_Version.stLibVersion_Tc2_System` | `[3 0 10 0 2 0 0 0 1 0 0 0 51 46 49 48 46 50 46 48 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol Global_Version.stLibVersion_Tc3_Module
| `Global_Version.stLibVersion_Tc3_Module` | `[3 0 4 0 7 0 0 0 1 0 0 0 51 46 52 46 55 46 48 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol LREAL_CONST.DEFAULT
| `LREAL_CONST.DEFAULT` | `[16 1 250 222 0 0 248 127]` |
[PASS] Read symbol LREAL_CONST.DEFAULT_NEGATIVE
| `LREAL_CONST.DEFAULT_NEGATIVE` | `[17 1 250 222 0 0 248 127]` |
[PASS] Read symbol LREAL_CONST.IGNORE
| `LREAL_CONST.IGNORE` | `[16 94 190 16 0 0 248 127]` |
[PASS] Read symbol LREAL_CONST.INFINITY
| `LREAL_CONST.INFINITY` | `[0 0 0 0 0 0 240 127]` |
[PASS] Read symbol LREAL_CONST.INFINITY_NEGATIVE
| `LREAL_CONST.INFINITY_NEGATIVE` | `[0 0 0 0 0 0 240 255]` |
[PASS] Read symbol LREAL_CONST.INVALID
| `LREAL_CONST.INVALID` | `[208 17 202 28 0 0 248 127]` |
[PASS] Read symbol LREAL_CONST.MAXIMUM
| `LREAL_CONST.MAXIMUM` | `[255 255 255 255 0 0 248 127]` |
[PASS] Read symbol LREAL_CONST.MAXIMUM_NEGATIVE
| `LREAL_CONST.MAXIMUM_NEGATIVE` | `[254 255 255 255 0 0 248 127]` |
[PASS] Read symbol LREAL_CONST.NAN
| `LREAL_CONST.NAN` | `[0 0 0 0 0 0 248 255]` |
[PASS] Read symbol MAIN.arrDint
| `MAIN.arrDint` | `[0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol MAIN.bBool
| `MAIN.bBool` | `[0]` |
[PASS] Read symbol MAIN.byByte
| `MAIN.byByte` | `[44]` |
[PASS] Read symbol MAIN.byWord
| `MAIN.byWord` | `[0 0]` |
[PASS] Read symbol MAIN.fbRpc
| `MAIN.fbRpc` | `[160 253 5 7 135 198 255 255 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol MAIN.rReal
| `MAIN.rReal` | `[0 0 0 0]` |
[PASS] Read symbol MAIN.stTest
| `MAIN.stTest` | `[0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerActive
| `TwinCAT_PreventOnlineChangeGvl.PlcProfilerActive` | `[0]` |
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerConfigChecksum
| `TwinCAT_PreventOnlineChangeGvl.PlcProfilerConfigChecksum` | `[0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.WriteLineIDs
| `TwinCAT_PreventOnlineChangeGvl.WriteLineIDs` | `[0]` |
[PASS] Read symbol TwinCAT_SystemInfoVarList.__PlcTask
| `TwinCAT_SystemInfoVarList.__PlcTask` | `[2 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol TwinCAT_SystemInfoVarList._AppInfo
| `TwinCAT_SystemInfoVarList._AppInfo` | `[0 32 80 8 1 0 0 0 0 0 0 0 0 0 0 0 83 3 1 0 118 190 50 107 0 0 0 0 1 1 0 0 160 75 29 241 134 198 255 255 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 80 111 114 116 95 56 53 49 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 85 110 116 105 116 108 101 100 49 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskInfo
| `TwinCAT_SystemInfoVarList._TaskInfo` | `[1 32 80 8 160 134 1 0 20 0 94 1 192 240 167 0 128 30 149 32 80 55 210 11 11 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 85 110 116 105 116 108 101 100 49 95 80 108 99 84 97 115 107 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0]` |
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskOid_PlcTask
| `TwinCAT_SystemInfoVarList._TaskOid_PlcTask` | `[48 0 1 2]` |
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskPouOid_PlcTask
| `TwinCAT_SystemInfoVarList._TaskPouOid_PlcTask` | `[1 32 80 8]` |

Total symbols: 27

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
- Supported data types: [3 4 5 17 18 19 30 33 65]
- Number of data types: 9

### Array Read/Write

[FAIL] WriteArray MAIN.arrDint: ads: client.Write: symbol version invalid (0x0711)

### Handle-Based Read/Write

[PASS] CreateHandle MAIN.byByte
- Handle: 1006632974
[PASS] ReadByHandle MAIN.byByte
- Raw value: [42]
[PASS] WriteByHandle 43
[PASS] ReadByHandle after WriteByHandle
- Read-back bytes: [43]
[PASS] Verify handle write value is 43
[FAIL] ReadWriteByHandle MAIN.byByte: ads: client.ReadWrite: symbol not found (0x0710)

### Name-Based Raw Read/Write

[PASS] ReadByName MAIN.byByte
- Raw value: [43]
[PASS] WriteByName 44
[PASS] ReadByName after WriteByName
- Read-back bytes: [44]
[PASS] Verify name write value is 44

### Raw ReadWrite

[FAIL] ReadWrite MAIN.byByte: ads: client.ReadWrite: symbol not found (0x0710)
[PASS] DeleteHandle MAIN.byByte

### ADS Notifications

[PASS] AddNotification MAIN.byByte
- Notification handle: 2
[PASS] Receive ADS notification sample
- Timestamp: 2026-12-28 21:14:56.86 +0100 CET
- Handle: 2
- Value: [44]
[PASS] DeleteNotification

### ADS Control

[PASS] WriteControl using current state

## Overall Result

Overall status: FAIL

Test completed at: 2026-12-28 21:14:46
