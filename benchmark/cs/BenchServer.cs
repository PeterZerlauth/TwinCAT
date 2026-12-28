// SPDX-License-Identifier: MIT
//
// BenchServer — the benchmark symbol table for the C# full-stack sweep.
// Mirrors the Go bench server: BENCH.i32 plus one raw blob symbol per
// swept size, served through the Beckhoff symbolic server framework.
using System;
using System.Collections.Concurrent;
using System.Reflection;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using TwinCAT.Ads;
using TwinCAT.Ads.Server;
using TwinCAT.Ads.Server.TypeSystem;
using TwinCAT.Ads.TypeSystem;
using TwinCAT.TypeSystem;

namespace BenchCs
{
    /// <summary>ADS server serving the benchmark symbol table.</summary>
    public sealed class BenchServer : AdsSymbolicServer
    {
        /// <summary>Swept payload sizes, matching the Go sweep.</summary>
        public static readonly int[] Sizes = { 1, 64, 1024, 65536, 1048576 };

        /// <summary>DINT symbol used by the notification cells.</summary>
        public const string NotifySymbol = "BENCH.i32";

        private const ushort Port = 25000;
        private const string Name = "BENCHSERVER";

        private readonly ConcurrentDictionary<ISymbol, byte[]> _values = new ConcurrentDictionary<ISymbol, byte[]>();
        private readonly SymbolicAnyTypeMarshaler _marshaler = new SymbolicAnyTypeMarshaler(Encoding.UTF8);

        /// <summary>Hosts the server on the local router loopback.</summary>
        /// <remarks>
        /// Built without an ILoggerFactory on purpose: the Beckhoff
        /// stack's logging is console I/O that would skew the sweep
        /// (especially the erroring cells). The (port, name) ctor still
        /// registers on the in-process router.
        /// </remarks>
        public BenchServer()
            : base(Port, Name)
        {
        }

        /// <summary>Symbol name for one swept payload size.</summary>
        public static string NameForSize(int size) => "BENCH.size" + size;

        /// <summary>Deterministic write payload, same as the Go sweep.</summary>
        public static byte[] MakePayload(int size)
        {
            var p = new byte[size];
            for (int i = 0; i < size; i++) p[i] = (byte)(i*7 + 13);
            return p;
        }

        protected override void OnCreateSymbols()
        {
            var dtDInt = new PrimitiveType("DINT", typeof(int));
            var dtByte = new PrimitiveType("BYTE", typeof(byte));
            DataArea main = new DataArea("MAIN", 0x01, 0x1000, 0x200000);
            symbolFactory!.AddType(dtDInt).AddType(dtByte).AddDataArea(main);
            symbolFactory.AddSymbol(NotifySymbol, dtDInt, main);
            _values[Symbols[NotifySymbol]] = new byte[] { 7, 0, 0, 0 };
            foreach (int size in Sizes)
            {
                IDimensionCollection dims = new DimensionCollection().AddDimension(new Dimension(0, size));
                var dtArray = new ArrayType(dtByte, dims);
                symbolFactory.AddType(dtArray);
                symbolFactory.AddSymbol(NameForSize(size), dtArray, main);
                _values[Symbols[NameForSize(size)]] = MakePayload(size);
            }
        }

        protected override AdsErrorCode OnReadRawValue(ISymbol symbol, Span<byte> span)
        {
            if (!_values.TryGetValue(symbol, out var src) || src == null) return AdsErrorCode.DeviceSymbolNotFound;
            if (span.Length > src.Length) return AdsErrorCode.DeviceInvalidSize;
            src.AsSpan(0, span.Length).CopyTo(span);
            return AdsErrorCode.NoError;
        }

        protected override AdsErrorCode OnWriteRawValue(ISymbol symbol, ReadOnlySpan<byte> span)
        {
            if (!_values.TryGetValue(symbol, out var dst) || dst == null) return AdsErrorCode.DeviceSymbolNotFound;
            if (span.Length > dst.Length) return AdsErrorCode.DeviceInvalidSize;
            span.CopyTo(dst);
            return AdsErrorCode.NoError;
        }

        protected override AdsErrorCode OnGetValue(ISymbol symbol, out object value)
        {
            if (_values.TryGetValue(symbol, out var raw) && raw != null &&
                _marshaler.Unmarshal(symbol, raw, null, out value) > 0)
            {
                return AdsErrorCode.NoError;
            }
            value = null!;
            return AdsErrorCode.DeviceSymbolNotFound;
        }

        protected override AdsErrorCode OnSetValue(ISymbol symbol, object value, out bool valueChanged)
        {
            valueChanged = true;
            var span = new byte[symbol.ByteSize];
            if (!_marshaler.TryMarshal(symbol, value, span, out _)) return AdsErrorCode.DeviceInvalidSize;
            _values[symbol] = span;
            return AdsErrorCode.NoError;
        }

        protected override Task<ResultReadDeviceState> OnReadDeviceStateAsync(AmsAddress sender, uint invokeId, CancellationToken cancel)
            => Task.FromResult(ResultReadDeviceState.CreateSuccess(new StateInfo(AdsState.Run, 0)));

        // Handle-based atomic read+write (0xF005). The base server routes
        // this to a private dispatcher with no overridable hook, so it is
        // served here: resolve handle -> symbol, read the current value,
        // then write the payload. Other index groups (e.g. 0xF003 handle
        // creation) delegate to the base.
        private HandleTable<string>? _handleTable;
        private bool _handleTableTried;

        protected override Task<ResultReadWriteBytes> OnReadWriteAsync(
            AmsAddress sender, uint invokeId, uint indexGroup, uint indexOffset,
            int readLength, ReadOnlyMemory<byte> writeData, CancellationToken cancel)
        {
            if (indexGroup == 0xF005 && TryResolveSymbol(indexOffset, out var symbol))
            {
                var buf = new byte[readLength];
                OnReadRawValue(symbol, buf);
                if (writeData.Length > 0) OnWriteRawValue(symbol, writeData.Span);
                return Task.FromResult(new ResultReadWriteBytes(AdsErrorCode.NoError, buf, invokeId));
            }
            return base.OnReadWriteAsync(sender, invokeId, indexGroup, indexOffset, readLength, writeData, cancel);
        }

        // TryResolveSymbol maps a variable handle to its symbol. The base
        // server's handle table is a private field, fetched once here and
        // cached; lookups then use the public HandleTable<string> API
        // (pinned to AdsLib 8.0.123).
        private bool TryResolveSymbol(uint handle, out ISymbol symbol)
        {
            symbol = null!;
            if (!_handleTableTried)
            {
                _handleTableTried = true;
                try
                {
                    _handleTable = typeof(AdsSymbolicServer)
                        .GetField("handleTable", BindingFlags.NonPublic | BindingFlags.Instance)
                        ?.GetValue(this) as HandleTable<string>;
                }
                catch
                {
                    _handleTable = null;
                }
            }
            if (_handleTable == null) return false;
            if (!_handleTable.TryGetReferencedItem(handle, out var name)) return false;
            if (string.IsNullOrEmpty(name)) return false;
            try
            {
                symbol = Symbols[name];
            }
            catch
            {
                return false;
            }
            return symbol != null;
        }
    }
}