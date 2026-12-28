

using System;
using TwinCAT;
using TwinCAT.Ads;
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
    Console.WriteLine($"  {symbol.InstancePath} ({symbol.DataType.Name})");
}

// List PLC data types
Console.WriteLine("\nPLC Data Types:");

foreach (IDataType dataType in dataTypes)
{
    Console.WriteLine($"  {dataType.Name}");
}

Connected!
AdsExplorer.Console.dll (27668): Loaded 'C:\Program Files\dotnet\shared\Microsoft.NETCore.App\10.0.16\System.Linq.dll'. Skipped loading symbols. Module is optimized and the debugger option 'Just My Code' is enabled.
AdsExplorer.Console.dll (27668): Loaded 'C:\Program Files\dotnet\shared\Microsoft.NETCore.App\10.0.16\System.ComponentModel.dll'. Skipped loading symbols. Module is optimized and the debugger option 'Just My Code' is enabled.
AdsExplorer.Console.dll (27668): Loaded 'C:\Program Files\dotnet\shared\Microsoft.NETCore.App\10.0.16\System.Threading.ThreadPool.dll'. Skipped loading symbols. Module is optimized and the debugger option 'Just My Code' is enabled.
ADS State: Run
Device State: 0

Symbol loader initialized.
AdsExplorer.Console.dll (27668): Loaded 'C:\Program Files\dotnet\shared\Microsoft.NETCore.App\10.0.16\System.Collections.Specialized.dll'. Skipped loading symbols. Module is optimized and the debugger option 'Just My Code' is enabled.
AdsExplorer.Console.dll (27668): Loaded 'C:\Program Files\dotnet\shared\Microsoft.NETCore.App\10.0.16\System.Diagnostics.StackTrace.dll'. Skipped loading symbols. Module is optimized and the debugger option 'Just My Code' is enabled.
Symbols: 29
Data types: 65

PLC Symbols:
  Global_Version.stLibVersion_Tc2_Standard (ST_LibVersion)
  Global_Version.stLibVersion_Tc2_System (ST_LibVersion)
  Global_Version.stLibVersion_Tc3_Module (ST_LibVersion)
  LREAL_CONST.DEFAULT (LREAL)
  LREAL_CONST.DEFAULT_NEGATIVE (LREAL)
  LREAL_CONST.IGNORE (LREAL)
  LREAL_CONST.INFINITY (LREAL)
  LREAL_CONST.I
