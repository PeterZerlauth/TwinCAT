PLC ADS Client Test
===================

[portConnect] router=192.168.56.1.1.1 port=33037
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
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 1D 00 00 00
[roundTrip] -> cmd=0x0002 grp=0xF00B off=0 len=12 invokeId=3
[roundTrip] <- invokeId=3 flags=0x5 err=0x0 len=3160
[roundTrip]    resp[0:12]=00 00 00 00 50 0C 00 00 68 00 00 00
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
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388520 len=12 invokeId=7
[roundTrip] <- invokeId=7 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 10 01 FA DE
[PASS] Read symbol LREAL_CONST.DEFAULT
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388552 len=12 invokeId=8
[roundTrip] <- invokeId=8 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 11 01 FA DE
[PASS] Read symbol LREAL_CONST.DEFAULT_NEGATIVE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388528 len=12 invokeId=9
[roundTrip] <- invokeId=9 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 10 5E BE 10
[PASS] Read symbol LREAL_CONST.IGNORE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388576 len=12 invokeId=10
[roundTrip] <- invokeId=10 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 00 00 00 00
[PASS] Read symbol LREAL_CONST.INFINITY
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388584 len=12 invokeId=11
[roundTrip] <- invokeId=11 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 00 00 00 00
[PASS] Read symbol LREAL_CONST.INFINITY_NEGATIVE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388536 len=12 invokeId=12
[roundTrip] <- invokeId=12 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 D0 11 CA 1C
[PASS] Read symbol LREAL_CONST.INVALID
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388544 len=12 invokeId=13
[roundTrip] <- invokeId=13 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 FF FF FF FF
[PASS] Read symbol LREAL_CONST.MAXIMUM
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388560 len=12 invokeId=14
[roundTrip] <- invokeId=14 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 FE FF FF FF
[PASS] Read symbol LREAL_CONST.MAXIMUM_NEGATIVE
[roundTrip] -> cmd=0x0002 grp=0x4040 off=388568 len=12 invokeId=15
[roundTrip] <- invokeId=15 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 00 00 00 00
[PASS] Read symbol LREAL_CONST.NAN
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387144 len=12 invokeId=16
[roundTrip] <- invokeId=16 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 10 00 00 00 00 00 00 00
[PASS] Read symbol MAIN.arrDint
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387137 len=12 invokeId=17
[roundTrip] <- invokeId=17 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 00
[PASS] Read symbol MAIN.bBool
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387136 len=12 invokeId=18
[roundTrip] <- invokeId=18 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 00
[PASS] Read symbol MAIN.byByte
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387138 len=12 invokeId=19
[roundTrip] <- invokeId=19 flags=0x5 err=0x0 len=10
[roundTrip]    resp[0:10]=00 00 00 00 02 00 00 00 00 00
[PASS] Read symbol MAIN.byWord
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387240 len=12 invokeId=20
[roundTrip] <- invokeId=20 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 10 00 00 00 A8 F0 05 07
[PASS] Read symbol MAIN.fbRpc
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387140 len=12 invokeId=21
[roundTrip] <- invokeId=21 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 00 00 00 00
[PASS] Read symbol MAIN.rReal
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387172 len=12 invokeId=22
[roundTrip] <- invokeId=22 flags=0x5 err=0x0 len=40
[roundTrip]    resp[0:12]=00 00 00 00 20 00 00 00 00 00 00 00
[PASS] Read symbol MAIN.sText
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387160 len=12 invokeId=23
[roundTrip] <- invokeId=23 flags=0x5 err=0x0 len=20
[roundTrip]    resp[0:12]=00 00 00 00 0C 00 00 00 00 00 00 00
[PASS] Read symbol MAIN.stTest
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387204 len=12 invokeId=24
[roundTrip] <- invokeId=24 flags=0x5 err=0x0 len=40
[roundTrip]    resp[0:12]=00 00 00 00 20 00 00 00 00 00 00 00
[PASS] Read symbol MAIN.sWText
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387237 len=12 invokeId=25
[roundTrip] <- invokeId=25 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 00
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerActive
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387256 len=12 invokeId=26
[roundTrip] <- invokeId=26 flags=0x5 err=0x0 len=73
[roundTrip]    resp[0:12]=00 00 00 00 41 00 00 00 00 00 00 00
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.PlcProfilerConfigChecksum
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387236 len=12 invokeId=27
[roundTrip] <- invokeId=27 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 00
[PASS] Read symbol TwinCAT_PreventOnlineChangeGvl.WriteLineIDs
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387760 len=12 invokeId=28
[roundTrip] <- invokeId=28 flags=0x5 err=0x0 len=120
[roundTrip]    resp[0:12]=00 00 00 00 70 00 00 00 02 00 00 00
[PASS] Read symbol TwinCAT_SystemInfoVarList.__PlcTask
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387368 len=12 invokeId=29
[roundTrip] <- invokeId=29 flags=0x5 err=0x0 len=264
[roundTrip]    resp[0:12]=00 00 00 00 00 01 00 00 00 20 50 08
[PASS] Read symbol TwinCAT_SystemInfoVarList._AppInfo
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387624 len=12 invokeId=30
[roundTrip] <- invokeId=30 flags=0x5 err=0x0 len=136
[roundTrip]    resp[0:12]=00 00 00 00 80 00 00 00 01 20 50 08
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskInfo
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387752 len=12 invokeId=31
[roundTrip] <- invokeId=31 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 30 00 01 02
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskOid_PlcTask
[roundTrip] -> cmd=0x0002 grp=0x4040 off=387364 len=12 invokeId=32
[roundTrip] <- invokeId=32 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 01 20 50 08
[PASS] Read symbol TwinCAT_SystemInfoVarList._TaskPouOid_PlcTask

Total symbols: 29 (11 with attributes)
[roundTrip] -> cmd=0x0001 len=0 invokeId=33
[roundTrip] <- invokeId=33 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 03 01 60 08 50 6C 63 33
[PASS] Read device information
- Device: Plc30 App
- Version: 3.1.2144
[PASS] Read symbol information MAIN.byByte
- Name: MAIN.byByte
- Type: BYTE
- Size: 1
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=34
[roundTrip] <- invokeId=34 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0E 00 00 41
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519054 len=12 invokeId=35
[roundTrip] <- invokeId=35 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 00
[PASS] ReadAny MAIN.byByte
- Initial value: 0
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519054 len=13 invokeId=36
[roundTrip] <- invokeId=36 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny 42 to MAIN.byByte
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519054 len=12 invokeId=37
[roundTrip] <- invokeId=37 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2A
[PASS] ReadAny after WriteAny
- Read-back value: 42
[PASS] Verify typed write value is 42
[roundTrip] -> cmd=0x0002 grp=0xF00C off=0 len=12 invokeId=38
[roundTrip] <- invokeId=38 flags=0x5 err=0x0 len=16
[roundTrip]    resp[0:12]=00 00 00 00 08 00 00 00 1D 00 00 00
[roundTrip] -> cmd=0x0002 grp=0xF00B off=0 len=12 invokeId=39
[roundTrip] <- invokeId=39 flags=0x5 err=0x0 len=3160
[roundTrip]    resp[0:12]=00 00 00 00 50 0C 00 00 68 00 00 00
[PASS] Read supported data types
- Supported data types: [3 4 5 17 18 19 30 31 33 65]
- Number of data types: 10
[roundTrip] -> cmd=0x0002 grp=0xF00F off=0 len=12 invokeId=40
[roundTrip] <- invokeId=40 flags=0x5 err=0x0 len=72
[roundTrip]    resp[0:12]=00 00 00 00 40 00 00 00 1D 00 00 00
[roundTrip] -> cmd=0x0002 grp=0xF00E off=0 len=12 invokeId=41
[roundTrip] <- invokeId=41 flags=0x5 err=0x0 len=15112
[roundTrip]    resp[0:12]=00 00 00 00 00 3B 00 00 68 01 00 00
[FAIL] List PLC data types: ads: data type "_Implicit_Jitter_Distribution" sections end at 372, entry length 360
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=29 invokeId=42
[roundTrip] <- invokeId=42 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0C 00 00 41
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519052 len=28 invokeId=43
[roundTrip] <- invokeId=43 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteArray MAIN.arrDint
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519052 len=12 invokeId=44
[roundTrip] <- invokeId=44 flags=0x5 err=0x0 len=24
[roundTrip]    resp[0:12]=00 00 00 00 10 00 00 00 64 00 00 00
[PASS] ReadArray after WriteArray
- Array values: [100 200 300 400]
[PASS] Verify array values
[PASS] CreateHandle MAIN.byByte
- Handle: 1090519054
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519054 len=12 invokeId=45
[roundTrip] <- invokeId=45 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2A
[PASS] ReadByHandle MAIN.byByte
- Raw value: [42]
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519054 len=13 invokeId=46
[roundTrip] <- invokeId=46 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteByHandle 43
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519054 len=12 invokeId=47
[roundTrip] <- invokeId=47 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2B
[PASS] ReadByHandle after WriteByHandle
- Read-back bytes: [43]
[PASS] Verify handle write value is 43
- TC3 serves atomic RW on 0xF003 (name to handle); value RW on 0xF005 stays separate.
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=48
[roundTrip] <- invokeId=48 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0F 00 00 41
[PASS] ReadWrite 0xF003 for MAIN.byWord handle
- Handle from atomic RW: 1090519055
[roundTrip] -> cmd=0x0003 grp=0xF006 off=0 len=16 invokeId=49
[roundTrip] <- invokeId=49 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] DeleteHandle atomic handle
[roundTrip] -> cmd=0x0009 grp=0xF004 off=0 len=28 invokeId=50
[roundTrip] <- invokeId=50 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2B
[PASS] ReadByName MAIN.byByte
- Raw value: [43]
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519054 len=13 invokeId=51
[roundTrip] <- invokeId=51 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteByName 44
[roundTrip] -> cmd=0x0009 grp=0xF004 off=0 len=28 invokeId=52
[roundTrip] <- invokeId=52 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 2C
[PASS] ReadByName after WriteByName
- Read-back bytes: [44]
[PASS] Verify name write value is 44
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=27 invokeId=53
[roundTrip] <- invokeId=53 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 12 00 00 41
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519058 len=44 invokeId=54
[roundTrip] <- invokeId=54 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.sText
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519058 len=12 invokeId=55
[roundTrip] <- invokeId=55 flags=0x5 err=0x0 len=40
[roundTrip]    resp[0:12]=00 00 00 00 20 00 00 00 68 65 6C 6C
[PASS] ReadAny MAIN.sText
- MAIN.sText read-back: "hello PLC"
[PASS] Verify MAIN.sText value
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=56
[roundTrip] <- invokeId=56 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 14 00 00 41
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519060 len=44 invokeId=57
[roundTrip] <- invokeId=57 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.sWText
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519060 len=12 invokeId=58
[roundTrip] <- invokeId=58 flags=0x5 err=0x0 len=40
[roundTrip]    resp[0:12]=00 00 00 00 20 00 00 00 77 00 69 00
[PASS] ReadAny MAIN.sWText
- MAIN.sWText read-back: "wide text"
[PASS] Verify MAIN.sWText value
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519058 len=44 invokeId=59
[roundTrip] <- invokeId=59 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteValue[string] MAIN.sText
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519058 len=12 invokeId=60
[roundTrip] <- invokeId=60 flags=0x5 err=0x0 len=40
[roundTrip]    resp[0:12]=00 00 00 00 20 00 00 00 67 65 6E 65
[PASS] ReadValue[string] after WriteValue
- ReadValue: "generic API"
[PASS] Verify ReadValue[string] value
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=61
[roundTrip] <- invokeId=61 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 13 00 00 41
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519059 len=24 invokeId=62
[roundTrip] <- invokeId=62 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteStruct MAIN.stTest
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519059 len=12 invokeId=63
[roundTrip] <- invokeId=63 flags=0x5 err=0x0 len=20
[roundTrip]    resp[0:12]=00 00 00 00 0C 00 00 00 07 00 00 00
[PASS] ReadStruct after WriteStruct
- Struct values: [7 true 2.5]
[PASS] Verify struct values
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=32 invokeId=64
[roundTrip] <- invokeId=64 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 00 00 80 41
[roundTrip] -> cmd=0x0009 grp=0xF005 off=1098907648 len=16 invokeId=65
[roundTrip] <- invokeId=65 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=00 00 00 00 00 00 00 00
[roundTrip] -> cmd=0x0003 grp=0xF006 off=0 len=16 invokeId=66
[roundTrip] <- invokeId=66 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] InvokeRpcMethod NoOp
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=34 invokeId=67
[roundTrip] <- invokeId=67 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 01 00 80 41
[roundTrip] -> cmd=0x0009 grp=0xF009 off=0 len=34 invokeId=68
[roundTrip] <- invokeId=68 flags=0x5 err=0x0 len=115
[roundTrip]    resp[0:12]=00 00 00 00 6B 00 00 00 6B 00 00 00
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1098907649 len=12 invokeId=69
[roundTrip] <- invokeId=69 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 01 00 00 00
[PASS] ReadAny MAIN.fbRpc.nCalls
- nCalls after NoOp: 1
[PASS] Verify nCalls is non-zero
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=33 invokeId=70
[roundTrip] <- invokeId=70 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 03 00 80 41
[roundTrip] -> cmd=0x0009 grp=0xF005 off=1098907651 len=24 invokeId=71
[roundTrip] <- invokeId=71 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 2A 00 00 00
[roundTrip] -> cmd=0x0003 grp=0xF006 off=0 len=16 invokeId=72
[roundTrip] <- invokeId=72 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] InvokeRpcMethod Add(20, 22)
- Add(20, 22) = 42
[PASS] Verify Add returns 42
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=73
[roundTrip] <- invokeId=73 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0F 00 00 41
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519055 len=14 invokeId=74
[roundTrip] <- invokeId=74 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.byWord
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519055 len=12 invokeId=75
[roundTrip] <- invokeId=75 flags=0x5 err=0x0 len=10
[roundTrip]    resp[0:10]=00 00 00 00 02 00 00 00 D2 04
[PASS] ReadAny MAIN.byWord
- MAIN.byWord read-back: 1234
[PASS] Verify MAIN.byWord value
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=27 invokeId=76
[roundTrip] <- invokeId=76 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 11 00 00 41
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519057 len=16 invokeId=77
[roundTrip] <- invokeId=77 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.rReal
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519057 len=12 invokeId=78
[roundTrip] <- invokeId=78 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 00 00 60 40
[PASS] ReadAny MAIN.rReal
- MAIN.rReal read-back: 3.5
[PASS] Verify MAIN.rReal value
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=27 invokeId=79
[roundTrip] <- invokeId=79 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0D 00 00 41
[roundTrip] -> cmd=0x0003 grp=0xF005 off=1090519053 len=13 invokeId=80
[roundTrip] <- invokeId=80 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] WriteAny MAIN.bBool
[roundTrip] -> cmd=0x0002 grp=0xF005 off=1090519053 len=12 invokeId=81
[roundTrip] <- invokeId=81 flags=0x5 err=0x0 len=9
[roundTrip]    resp[0:9]=00 00 00 00 01 00 00 00 01
[PASS] ReadAny MAIN.bBool
- MAIN.bBool read-back: true
[PASS] Verify MAIN.bBool value
[roundTrip] -> cmd=0x0003 grp=0xF006 off=0 len=16 invokeId=82
[roundTrip] <- invokeId=82 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] DeleteHandle MAIN.byByte
[roundTrip] -> cmd=0x0009 grp=0xF003 off=0 len=28 invokeId=83
[roundTrip] <- invokeId=83 flags=0x5 err=0x0 len=12
[roundTrip]    resp[0:12]=00 00 00 00 04 00 00 00 0E 00 00 41
[roundTrip] -> cmd=0x0006 len=40 invokeId=84
[roundTrip] <- invokeId=84 flags=0x5 err=0x0 len=8
[roundTrip]    resp[0:8]=00 00 00 00 01 00 00 00
[PASS] AddNotification MAIN.byByte
- Notification handle: 1
[PASS] Receive ADS notification sample
- Timestamp: 2026-12-28 23:16:18.751 +0100 CET
- Handle: 1
- Value: [44]
[roundTrip] -> cmd=0x0007 len=4 invokeId=85
[roundTrip] <- invokeId=85 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=00 00 00 00
[PASS] DeleteNotification
[roundTrip] -> cmd=0x0005 len=8 invokeId=86
[roundTrip] <- invokeId=86 flags=0x5 err=0x0 len=4
[roundTrip]    resp[0:4]=12 07 00 00
[PASS] WriteControl using current state
Overall status: FAIL

Test completed at: 2026-12-28 23:16:18

Result report written to result.md
[Close.func1] closing
