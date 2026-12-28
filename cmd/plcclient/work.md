

using System;
using TwinCAT;
using TwinCAT.Ads;
using TwinCAT.Ads.Internal;
using TwinCAT.Ads.TypeSystem;
using TwinCAT.TypeSystem;

using var client = new AdsClient();

// Connect to PLC
client.Connect("127.0.0.1.1.1", 851);
Console.WriteLine("Connected!");

// Read device state
var state = client.ReadState();

Console.WriteLine($"ADS State: {state.AdsState}");
Console.WriteLine($"Device State: {state.DeviceState}");


SymbolLoaderSettings settings = new SymbolLoaderSettings(SymbolsLoadMode.Flat);
// Load PLC symbols and data types
ISymbolLoader loader = SymbolLoaderFactory.Create(client, settings);

Console.WriteLine("\nSymbol loader initialized.");

// Access loaded symbols
var symbols = loader.Symbols;
var dataTypes = loader.DataTypes;

Console.WriteLine($"Symbols: {symbols.Count}");
Console.WriteLine($"Data types: {dataTypes.Count}");




// List PLC symbols
Console.WriteLine("\nPLC Symbols:");

foreach (ISymbol symbol in symbols)
{
    Console.WriteLine($"{symbol.InstancePath} ({symbol.DataType.Name})");


// {attribute 'OPC.UA.DA' := '1'}
    foreach (AdsAttributeEntry attribute in symbol.Attributes)
    {

        Console.WriteLine($"attribte  {attribute.Name}: {attribute.Value}");
    }
}

// List PLC data types
Console.WriteLine("\nPLC Data Types:");

foreach (IDataType dataType in dataTypes)
{
    Console.WriteLine($"  {dataType.Name}");
}

PLC Symbols:
Global_Version.stLibVersion_Tc2_Standard (ST_LibVersion)
Global_Version.stLibVersion_Tc2_System (ST_LibVersion)
Global_Version.stLibVersion_Tc3_Module (ST_LibVersion)
LREAL_CONST.DEFAULT (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.DEFAULT_NEGATIVE (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.IGNORE (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.INFINITY (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.INFINITY_NEGATIVE (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.INVALID (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.MAXIMUM (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.MAXIMUM_NEGATIVE (LREAL)
attribte  const_runtime_replaced: 
LREAL_CONST.NAN (LREAL)
attribte  const_runtime_replaced: 
MAIN.arrDint (ARRAY [0..3] OF DINT)
MAIN.bBool (BOOL)
MAIN.byByte (BYTE)
MAIN.byWord (WORD)
MAIN.fbRpc (FB_RealtcRpc)
MAIN.rReal (REAL)
MAIN.sText (STRING(31))
MAIN.stTest (ST_RealtcTest)
MAIN.sWText (WSTRING(15))
TwinCAT_PreventOnlineChangeGvl.PlcProfilerActive (BOOL)
TwinCAT_PreventOnlineChangeGvl.PlcProfilerConfigChecksum (STRING(64))
TwinCAT_PreventOnlineChangeGvl.WriteLineIDs (BOOL)
TwinCAT_SystemInfoVarList.__PlcTask (_Implicit_Task_Info)
attribte  TcContextName: PlcTask
TwinCAT_SystemInfoVarList._AppInfo (PlcAppSystemInfo)
TwinCAT_SystemInfoVarList._TaskInfo (ARRAY [1..1] OF PlcTaskSystemInfo)
TwinCAT_SystemInfoVarList._TaskOid_PlcTask (OTCID)
TwinCAT_SystemInfoVarList._TaskPouOid_PlcTask (OTCID)

PLC Data Types:
  _Implicit_Jitter_Distribution
  _Implicit_KindOfTask
  _Implicit_Task_Info
  AMSADDR
  AMSNETID
  ARRAY [0..3] OF DINT
  ARRAY [0..5] OF BYTE
  ARRAY [0..7] OF BYTE
  ARRAY [1..1] OF PlcTaskSystemInfo
  BOOL
  BYTE
  CLSID
  DINT
  DT
  DWORD
  EPlcPersistentStatus
  FB_RealtcRpc
  GUID
  HRESULT
  IID
  INT
  ITcBaseClassFactory
  ITComObjCon
  ITComObjectServer
  ITComObjInd
  ITComObjRes
  ITcUnknown
  LINT
  LREAL
  LREAL_CONST
  MAIN
  OTCID
  PlcAppSystemInfo
  PlcTaskSystemInfo
  POINTER TO _Implicit_Jitter_Distribution
  POINTER TO BYTE
  POINTER TO PVOID
  POINTER TO SINT
  POINTER TO STRING(80)
  PVOID
  REAL
  REFERENCE TO AMSADDR
  REFERENCE TO CLSID
  REFERENCE TO DINT
  REFERENCE TO IID
  REFERENCE TO ITComObjCon
  REFERENCE TO ITComObjInd
  REFERENCE TO PVOID
  REFERENCE TO UDINT
  REFERENCE TO WORD
  SINT
  ST_LibVersion
  ST_RealtcTest
  STRING(23)
  STRING(31)
  STRING(63)
  STRING(64)
  STRING(80)
  TwinCAT_PreventOnlineChangeGvl
  UDINT
  UINT
  USINT
  UXINT
  WORD
  WSTRING(15)
