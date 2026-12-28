PLC ADS Client Test
===================

[portConnect] router=192.168.56.1.1.1 port=32911
[Connect] target=127.0.0.1.1.1 port=851
[PASS] Connect to PLC
[roundTrip] -> cmd=0x0004 len=0 invokeId=1
[roundTrip] <- invokeId=1 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=00 00 00 00 05 00 00 00
[PASS] Read ADS/device state
- ADS State: 5
- Device State: 0
[roundTrip] -> cmd=0x0002 grp=0xF00C off=0 len=12 invokeId=2
[roundTrip] <- invokeId=2 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 1B 00 00 00
[roundTrip] -> cmd=0x0002 grp=0xF00B off=0 len=12 invokeId=3
[roundTrip] <- invokeId=3 flags=0x5 err=0x0 len=2936
[roundTrip]    resp[0:12]=00 00 00 00 70 0B 00 00 68 00 00 00
[PASS] List PLC symbols
[roundTrip] -> cmd=0x0002 grp=0x4040 off=384000 len=12 invokeId=4
[roundTrip] <- invokeId=4 flags=0x5 err=0x0 len=44
[roundTrip]    resp[0:12]=00 00 00 00 24 00 00 00 03 00 04 00
[PASS] Read symbol Global_Version.stLibVersion_Tc2_Standard
[roundTrip] -> cmd=0x0002 grp=0x4040 off=384036 len=12 invokeId=5
[roundTrip] <- invokeId=5 flags=0x5 err=0x0 len=44
[roundTrip]    resp[0:12]=00 00 00 00 24 00 00 00 03 00 0A 00
[PASS] Read symbol Global_Version.stLibVersion_Tc2_System
[roundTrip] -> cmd=0x0002 grp=0x4040 off=384072 len=12 invokeId=6
[roundTrip] <- invokeId=6 flags=0x5 err=0x0 len=44
[roundTrip]    resp[0:12]=00 00 00 00 24 00 00 00 03 00 04 00
[PASS] Read symbol Global_Version.stLibVersion_Tc3_Module
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388336 len=12 invokeId=7
[roundTrip] <- invokeId=7 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 10 01 FA DE
[PASS] Read symbol LREAL_CONST.DEFAULT
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388368 len=12 invokeId=8
[roundTrip] <- invokeId=8 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 11 01 FA DE
[PASS] Read symbol LREAL_CONST.DEFAULT_NEGATIVE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388344 len=12 invokeId=9
[roundTrip] <- invokeId=9 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 10 5E BE 10
[PASS] Read symbol LREAL_CONST.IGNORE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388392 len=12 invokeId=10
[roundTrip] <- invokeId=10 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 00 00 00 00
[PASS] Read symbol LREAL_CONST.INFINITY
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388400 len=12 invokeId=11
[roundTrip] <- invokeId=11 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 00 00 00 00
[PASS] Read symbol LREAL_CONST.INFINITY_NEGATIVE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388352 len=12 invokeId=12
[roundTrip] <- invokeId=12 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 D0 11 CA 1C
[PASS] Read symbol LREAL_CONST.INVALID
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388360 len=12 invokeId=13
[roundTrip] <- invokeId=13 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 FF FF FF FF
[PASS] Read symbol LREAL_CONST.MAXIMUM
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388376 len=12 invokeId=14
[roundTrip] <- invokeId=14 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 FE FF FF FF
[PASS] Read symbol LREAL_CONST.MAXIMUM_NEGATIVE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388384 len=12 invokeId=15
[roundTrip] <- invokeId=15 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 00 00 00 00
[PASS] Read symbol LREAL_CONST.NAN
[roundTrip] -> cmd=0x0002 grp=0x4040 off=392504 len=12 invokeId=16
[roundTrip] <- invokeId=16 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 10 00 00 00 64 00 00 00
[PASS] Read symbol MAIN.arrDint
[roundTrip] -> cmd=0x0002 grp=0x4040 off=392182 len=12 invokeId=17
[roundTrip] <- invokeId=17 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 01
[PASS] Read symbol MAIN.bBool
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387183 len=12 invokeId=18
[roundTrip] <- invokeId=18 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2C
[PASS] Read symbol MAIN.byByte
[roundTrip] -> cmd=0x0002 grp=0x4040 off=392180 len=12 invokeId=19
[roundTrip] <- invokeId=19 flags=0x5 err=0x0 len=10
[roundTrip]    resp[0:10]=00 00 00 00 02 00 00 00 D2 04
[PASS] Read symbol MAIN.byWord
[roundTrip] -> cmd=0x0002 grp=0x4040 off=392536 len=12 invokeId=20
[roundTrip] <- invokeId=20 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 10 00 00 00 A0 FD 05 07
[PASS] Read symbol MAIN.fbRpc
[roundTrip] -> cmd=0x0002 grp=0x4040 off=392444 len=12 invokeId=21
[roundTrip] <- invokeId=21 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 00 00 60 40
[PASS] Read symbol MAIN.rReal
[roundTrip] -> cmd=0x0002 grp=0x4040 off=392520 len=12 invokeId=22
[roundTrip] <- invokeId=22 flags=0x5 err=0x0 len=20
[roundTrip]    resp[0:12]=00 00 00 00 0C 00 00 00 00 00 00 00
[PASS] Read symbol MAIN.stTest
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387075 len=12 invokeId=23
[roundTrip] <- invokeId=23 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 00
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerActive
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387076 len=12 invokeId=24
[roundTrip] <- invokeId=24 flags=0x5 err=0x0 len=73
[roundTrip]    resp[0:12]=00 00 00 00 41 00 00 00 00 00 00 00
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerConfigChecksum
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387074 len=12 invokeId=25
[roundTrip] <- invokeId=25 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 00
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.WriteLineIDs
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387576 len=12 invokeId=26
[roundTrip] <- invokeId=26 flags=0x5 err=0x0 len=120
[roundTrip]    resp[0:12]=00 00 00 00 70 00 00 00 02 00 00 00
[PASS] Read symbol TwinCAT_SystemInfoVarList.__PlcTask
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387184 len=12 invokeId=27
[roundTrip] <- invokeId=27 flags=0x5 err=0x0 len=264
[roundTrip]    resp[0:12]=00 00 00 00 00 01 00 00 00 20 50 08
[PASS] Read symbol TwinCAT_SystemInfoVarList._AppInfo
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387440 len=12 invokeId=28
[roundTrip] <- invokeId=28 flags=0x5 err=0x0 len=136
[roundTrip]    resp[0:12]=00 00 00 00 80 00 00 00 01 20 50 08
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskInfo
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387572 len=12 invokeId=29
[roundTrip] <- invokeId=29 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 30 00 01 02
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskOid_PlcTask
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387568 len=12 invokeId=30
[roundTrip] <- invokeId=30 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 01 20 50 08
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskPouOid_PlcTask

Total symbols: 27
[roundTrip] -> cmd=0x0001 len=0 invokeId=31
[roundTrip] <- invokeId=31 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 03 01 60 08 50 6C 63 33
[PASS] Read device information
- Device: Plc30 App
- Version: 3.1.2144
[PASS] Read symbol information MAIN.byByte
- Name: MAIN.byByte
- Type: BYTE
- Size: 1
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=32
[roundTrip] <- invokeId=32 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0E 00 00 3C
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632974 len=12 invokeId=33
[roundTrip] <- invokeId=33 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2C
[PASS] ReadAny MAIN.byByte
- Initial value: 44
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1006632974 len=13 invokeId=34
[roundTrip] <- invokeId=34 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny 42 to MAIN.byByte
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632974 len=12 invokeId=35
[roundTrip] <- invokeId=35 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2A
[PASS] ReadAny after WriteAny
- Read-back value: 42
[PASS] Verify typed write value is 42
[roundTrip] -> cmd=0x0002 grp=0xF00C off=0 len=12 invokeId=36
[roundTrip] <- invokeId=36 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 1B 00 00 00
[roundTrip] -> cmd=0x0002 grp=0xF00B off=0 len=12 invokeId=37
[roundTrip] <- invokeId=37 flags=0x5 err=0x0 len=2936
[roundTrip]    resp[0:12]=00 00 00 00 70 0B 00 00 68 00 00 00
[PASS] Read supported data types
- Supported data types: [3 4 5 17 18 19 30 33 65]
- Number of data types: 9
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=29 invokeId=38
[roundTrip] <- invokeId=38 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0C 00 00 3C
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1006632972 len=28 invokeId=39
[roundTrip] <- invokeId=39 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteArray MAIN.arrDint
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632972 len=12 invokeId=40
[roundTrip] <- invokeId=40 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 10 00 00 00 64 00 00 00
[PASS] ReadArray after WriteArray
- Array values: [100 200 300 400]
[PASS] Verify array values
[PASS] CreateHandle MAIN.byByte
- Handle: 1006632974
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632974 len=12 invokeId=41
[roundTrip] <- invokeId=41 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2A
[PASS] ReadByHandle MAIN.byByte
- Raw value: [42]
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1006632974 len=13 invokeId=42
[roundTrip] <- invokeId=42 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteByHandle 43
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632974 len=12 invokeId=43
[roundTrip] <- invokeId=43 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2B
[PASS] ReadByHandle after WriteByHandle
- Read-back bytes: [43]
[PASS] Verify handle write value is 43
- TC3 serves atomic RW on 0xF003 (name to handle); value RW on 0xF005 stays separate.
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=44
[roundTrip] <- invokeId=44 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0F 00 00 3C
[PASS] ReadWrite 0xF003 for MAIN.byWord handle
- Handle from atomic RW: 1006632975
[roundTrip] -> cmd=0x0003 grp=0xF006 off=0 len=16 invokeId=45
[roundTrip] <- invokeId=45 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] DeleteHandle atomic handle
[roundTrip] -> cmd=0x0009 grp=0xF004 off=0 len=28 invokeId=46
[roundTrip] <- invokeId=46 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2B
[PASS] ReadByName MAIN.byByte
- Raw value: [43]
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1006632974 len=13 invokeId=47
[roundTrip] <- invokeId=47 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteByName 44
[roundTrip] -> cmd=0x0009 grp=0xF004 off=0 len=28 invokeId=48
[roundTrip] <- invokeId=48 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2C
[PASS] ReadByName after WriteByName
- Read-back bytes: [44]
[PASS] Verify name write value is 44
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=27 invokeId=49
[roundTrip] <- invokeId=49 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=10 07 00 00 00 00 00 00
[FAIL] WriteAny MAIN.sText: ads: client.ReadWrite: symbol not found (0x0710)
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=50
[roundTrip] <- invokeId=50 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=10 07 00 00 00 00 00 00
[FAIL] WriteAny MAIN.sWText: ads: client.ReadWrite: symbol not found (0x0710)
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=27 invokeId=51
[roundTrip] <- invokeId=51 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=10 07 00 00 00 00 00 00
[FAIL] WriteValue[string] MAIN.sText: ads: client.ReadWrite: symbol not found (0x0710)
[FAIL] WriteStruct MAIN.stTest: client.WriteStruct: MAIN.stTest is a 12-byte struct, got 9 bytes of fields
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=32 invokeId=52
[roundTrip] <- invokeId=52 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=10 07 00 00 00 00 00 00
[FAIL] InvokeRpcMethod NoOp: client.InvokeRpcMethod: MAIN.fbRpc#NoOp: ads: client.ReadWrite: symbol not found (0x0710)
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=33 invokeId=53
[roundTrip] <- invokeId=53 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=10 07 00 00 00 00 00 00
[FAIL] InvokeRpcMethod Add(20, 22): client.InvokeRpcMethod: MAIN.fbRpc#M_Add: ads: client.ReadWrite: symbol not found (0x0710)
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=54
[roundTrip] <- invokeId=54 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0F 00 00 3C
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1006632975 len=14 invokeId=55
[roundTrip] <- invokeId=55 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.byWord
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632975 len=12 invokeId=56
[roundTrip] <- invokeId=56 flags=0x5 err=0x0 len=10
[roundTrip]    resp[0:10]=00 00 00 00 02 00 00 00 D2 04
[PASS] ReadAny MAIN.byWord
- MAIN.byWord read-back: 1234
[PASS] Verify MAIN.byWord value
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=27 invokeId=57
[roundTrip] <- invokeId=57 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 11 00 00 3C
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1006632977 len=16 invokeId=58
[roundTrip] <- invokeId=58 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.rReal
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632977 len=12 invokeId=59
[roundTrip] <- invokeId=59 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 00 00 60 40
[PASS] ReadAny MAIN.rReal
- MAIN.rReal read-back: 3.5
[PASS] Verify MAIN.rReal value
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=27 invokeId=60
[roundTrip] <- invokeId=60 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0D 00 00 3C
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1006632973 len=13 invokeId=61
[roundTrip] <- invokeId=61 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.bBool
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1006632973 len=12 invokeId=62
[roundTrip] <- invokeId=62 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 01
[PASS] ReadAny MAIN.bBool
- MAIN.bBool read-back: true
[PASS] Verify MAIN.bBool value
[roundTrip] -> cmd=0x0003 grp=0xF006 off=0 len=16 invokeId=63
[roundTrip] <- invokeId=63 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] DeleteHandle MAIN.byByte
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=64
[roundTrip] <- invokeId=64 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0E 00 00 3C
[roundTrip] -> cmd=0x0006 len=40 invokeId=65
[roundTrip] <- invokeId=65 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=00 00 00 00 04 00 00 00
[PASS] AddNotification MAIN.byByte
- Notification handle: 4
[PASS] Receive ADS notification sample
- Timestamp: 2026-12-28 21:59:37.88 +0100 CET
- Handle: 4
- Value: [44]
[roundTrip] -> cmd=0x0007 len=4 invokeId=66
[roundTrip] <- invokeId=66 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] DeleteNotification
[roundTrip] -> cmd=0x0005 len=8 invokeId=67
[roundTrip] <- invokeId=67 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=12 07 00 00
[PASS] WriteControl using current state
Overall status: FAIL

Test completed at: 2026-12-28 21:59:27

Result report written to result.md
[Close.func1] closing
