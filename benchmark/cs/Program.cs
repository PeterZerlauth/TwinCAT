// SPDX-License-Identifier: MIT
//
// Program — entry point of the C# full-stack benchmark harness.
// Hosts a Beckhoff AMS router, the bench symbol server and the sweep
// client in one process; writes the same 8-column CSV as the other
// harnesses. The C# server does not serve the upload index groups
// (0xF00C returns 0 bytes), so list/dtypes/download are skipped.
using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.Extensions.Configuration;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;
using TwinCAT.Ads;
using TwinCAT.Ads.TcpRouter;

namespace BenchCs
{
    public static class Program
    {
        // Fixed-size commands, mirroring the Go sweep minus the upload
        // cells and syminfo (the C# client caches symbol metadata and its
        // CleanupSymbolTable NREs after the first ReadSymbol, so a per-op
        // wire 0xF009 read cannot be forced — see benchmark/README.md).
        private static readonly string[] FixedCommands =
            { "deviceinfo", "state", "hnd_by_name", "notify" };

        // Read commands are safe at every size. Write commands are swept
        // separately so the fragile 1MiB cells run last: the C# server
        // drops its router registration under sustained concurrent 1MiB
        // writes (see benchmark/README.md), so capturing everything else
        // first keeps the usable part of the baseline intact.
        private static readonly string[] ReadCommands = { "read_hnd", "read_name" };
        private static readonly string[] WriteCommands = { "write_hnd", "write_name", "rw_hnd" };
        private static readonly int[] SafeSizes = { 1, 64, 1024, 65536 };
        private const int LargeSize = 1048576;

        private static readonly int[] Sizes = { 1, 64, 1024, 65536, 1048576 };
        private static readonly int[] Concs = { 1, 4, 16, 64 };

        public static int Main(string[] args)
        {
            if (args.Length < 3)
            {
                Console.Error.WriteLine("usage: bench_cs <warmupMs> <measuredMs> <outFile>");
                return 2;
            }
            var warmup = TimeSpan.FromMilliseconds(
                int.Parse(args[0], CultureInfo.InvariantCulture));
            var measured = TimeSpan.FromMilliseconds(
                int.Parse(args[1], CultureInfo.InvariantCulture));
            string outFile = args[2];

            // No-op logging: the Beckhoff stack's default logger writes
            // to the console, and that I/O would skew the measurements
            // (especially the erroring cells). Keep the router and server
            // silent so only the wire is measured.
            using var loggers = NullLoggerFactory.Instance;
            using var cts = new CancellationTokenSource();
            AmsTcpIpRouter? router = null;
            BenchServer? server = null;
            try
            {
                var config = BuildConfig();
                (router, server) = StartStack(config, loggers, cts);

                var stack = new Stack
                {
                    Config = config,
                    Loggers = loggers,
                    ServerPort = server.ServerPort,
                };

                Console.WriteLine("== cs sweep: warmup {0} ms, measured {1} ms ==",
                    warmup.TotalMilliseconds, measured.TotalMilliseconds);
                var results = RunSweep(stack, warmup, measured, server);
                WriteCsv(outFile, results);
                Console.WriteLine("cs sweep done: {0} cells -> {1}", results.Count, outFile);
                return 0;
            }
            catch (Exception e)
            {
                Console.Error.WriteLine("bench_cs: " + e.Message);
                return 1;
            }
            finally
            {
                cts.Cancel();
                try { server?.Dispose(); } catch { }
                try { router?.Stop(); } catch { }
            }
        }

        // BuildConfig wires the in-process router configuration.
        // The env-var recipe is the one proven against the sandbox.
        private static IConfiguration BuildConfig()
        {
            Environment.SetEnvironmentVariable("AmsRouter__Name", "BenchRouter");
            Environment.SetEnvironmentVariable("AmsRouter__NetId", "42.42.42.42.1.1");
            Environment.SetEnvironmentVariable("AmsRouter__ChannelProtocol", "Ads");
            Environment.SetEnvironmentVariable("AmsRouter__LoopbackIP", "127.0.0.1");
            Environment.SetEnvironmentVariable("AmsRouter__LoopbackPort", "48900");
            Environment.SetEnvironmentVariable("Logging__LogLevel__Default", "Error");
            return new ConfigurationBuilder().AddEnvironmentVariables().Build();
        }

        // StartStack starts the router, then the server, waiting for both.
        private static (AmsTcpIpRouter Router, BenchServer Server) StartStack(
            IConfiguration config, ILoggerFactory loggers, CancellationTokenSource cts)
        {
            var router = new AmsTcpIpRouter(config, loggers);
            _ = router.StartAsync(cts.Token);
            for (int i = 0; i < 50 && !router.IsRunning; i++) Thread.Sleep(100);
            if (!router.IsRunning) throw new InvalidOperationException("router did not start");

            // The server is built logger-free (see BenchServer): the
            // Beckhoff logging would be console I/O skewing the sweep.
            var server = new BenchServer();
            _ = server.ConnectServerAndWaitAsync(cts.Token);
            for (int i = 0; i < 100 && !server.IsConnected; i++) Thread.Sleep(100);
            if (!server.IsConnected) throw new InvalidOperationException("server did not connect");

            return (router, server);
        }

        // RunSweep walks the cells in an order that captures the usable
        // baseline before the fragile part: fixed commands, the push cell,
        // then all reads, then writes at the safe sizes, and finally the
        // 1MiB writes. It stops as soon as the server drops its router
        // registration (the C# server cannot sustain concurrent 1MiB
        // writes), so whatever was measured is still returned and written.
        private static List<CellResult> RunSweep(Stack stack, TimeSpan warmup,
            TimeSpan measured, BenchServer server)
        {
            var results = new List<CellResult>();

            foreach (string cmd in FixedCommands)
                foreach (int conc in Concs)
                    if (!RunCell(results, server, cmd, 0, conc,
                        () => Sweep.MeasureOps(cmd, 0, conc, warmup, measured, stack,
                            conn => MakeOp(conn, cmd, 0, stack))))
                        return results;

            foreach (int conc in Concs)
                if (!RunCell(results, server, "notify_push", 0, conc,
                    () => Sweep.MeasurePush("notify_push", conc, warmup, measured, stack)))
                    return results;

            foreach (string cmd in ReadCommands)
                foreach (int size in Sizes)
                    foreach (int conc in Concs)
                        if (!RunCell(results, server, cmd, size, conc,
                            () => Sweep.MeasureOps(cmd, size, conc, warmup, measured, stack,
                                conn => MakeOp(conn, cmd, size, stack))))
                            return results;

            foreach (int size in SafeSizes)
                foreach (string cmd in WriteCommands)
                    foreach (int conc in Concs)
                        if (!RunCell(results, server, cmd, size, conc,
                            () => Sweep.MeasureOps(cmd, size, conc, warmup, measured, stack,
                                conn => MakeOp(conn, cmd, size, stack))))
                            return results;

            // 1MiB writes last: these are where the C# server gives up.
            foreach (string cmd in WriteCommands)
                foreach (int conc in Concs)
                    if (!RunCell(results, server, cmd, LargeSize, conc,
                        () => Sweep.MeasureOps(cmd, LargeSize, conc, warmup, measured, stack,
                            conn => MakeOp(conn, cmd, LargeSize, stack))))
                        return results;

            return results;
        }

        // RunCell measures one cell unless the server already dropped its
        // router registration, in which case it reports and returns false
        // so the sweep stops. A cell that throws is recorded as an error
        // row, so the sweep never crashes and the CSV stays complete.
        private static bool RunCell(List<CellResult> results, BenchServer server,
            string command, int size, int conc, Func<CellResult> cell)
        {
            if (!server.IsConnected)
            {
                Console.WriteLine("  !! server disconnected before {0} size={1} conc={2}; " +
                    "stopping sweep", command, size, conc);
                return false;
            }
            try
            {
                results.Add(cell());
                Report(results[results.Count - 1]);
            }
            catch (Exception e)
            {
                Console.WriteLine("  !! {0} size={1} conc={2} threw: {3}",
                    command, size, conc, Sweep.Truncate(e.Message, 200));
                results.Add(new CellResult
                {
                    Command = command,
                    Size = size,
                    Conc = conc,
                    Errors = 1,
                    FirstError = Sweep.Truncate(e.ToString(), 300),
                });
            }
            return true;
        }

        // MakeOp builds the per-worker op for one command. The wire
        // sequence mirrors the Go sweep's op factory. The buffer-based
        // Read/ReadWrite overloads are marked obsolete in favor of the
        // *AsResult variants; they are used deliberately here because
        // they match the Go/C++ wire sequences exactly and allocate
        // nothing per operation.
#pragma warning disable CS0618 // obsolete: buffer API used on purpose
        private static Action MakeOp(AdsConnection conn, string command, int size, Stack stack)
        {
            string name = size > 0 ? BenchServer.NameForSize(size) : BenchServer.NotifySymbol;
            // Each worker resolves its own handle on its own connection:
            // the C# server scopes a handle's write validity to the
            // connection that created it, so a handle made on a throw-away
            // setup session fails with 1808 on write.
            uint handle = command == "read_hnd" || command == "write_hnd" || command == "rw_hnd"
                ? conn.CreateVariableHandle(name)
                : 0;
            byte[] payload = BenchServer.MakePayload(size);
            byte[] nameBytes = Encoding.ASCII.GetBytes(name);

            switch (command)
            {
                case "deviceinfo":
                    return () => conn.ReadDeviceInfo();

                case "state":
                    return () => conn.ReadState();

                case "hnd_by_name":
                    byte[] hndBuf = new byte[4];
                    return () => conn.ReadWrite(0xF003, 0, hndBuf, nameBytes);

                case "notify":
                    return () =>
                    {
                        uint h = conn.AddDeviceNotification(
                            BenchServer.NotifySymbol, 4, stack.NotifySettings, null);
                        conn.DeleteDeviceNotification(h);
                    };

                case "read_hnd":
                    byte[] readBuf = new byte[size];
                    return () => conn.Read(0xF005, handle, readBuf);

                case "write_hnd":
                    return () => conn.Write(0xF005, handle, payload);

                case "rw_hnd":
                    byte[] rwBuf = new byte[size];
                    return () => conn.ReadWrite(0xF005, handle, rwBuf, payload);

                case "read_name":
                    return () => conn.ReadValue(name);

                case "write_name":
                    return () => conn.WriteValue(name, payload);
            }
            throw new ArgumentException("unknown command: " + command);
        }
#pragma warning restore CS0618

        // Report prints one cell's progress line, plus the first
        // exception when the cell recorded errors.
        private static void Report(CellResult r)
        {
            Console.WriteLine("  {0,-12} size={1,-7} conc={2,-2} ops/s={3,10:F1} " +
                "p50={4,8:F1}us p99={5,8:F1}us errors={6}",
                r.Command, r.Size, r.Conc, r.OpsPerSec, r.P50us, r.P99us, r.Errors);
            if (r.FirstError.Length > 0)
                Console.WriteLine("      first error: " + r.FirstError);
        }

        // WriteCsv emits the shared 8-column results format.
        private static void WriteCsv(string path, List<CellResult> results)
        {
            using var w = new StreamWriter(path);
            w.WriteLine("client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors");
            foreach (CellResult r in results)
            {
                w.WriteLine(string.Join(",",
                    "cs",
                    r.Command,
                    r.Size.ToString(CultureInfo.InvariantCulture),
                    r.Conc.ToString(CultureInfo.InvariantCulture),
                    r.OpsPerSec.ToString("F1", CultureInfo.InvariantCulture),
                    r.P50us.ToString("F1", CultureInfo.InvariantCulture),
                    r.P99us.ToString("F1", CultureInfo.InvariantCulture),
                    r.Errors.ToString(CultureInfo.InvariantCulture)));
            }
        }
    }
}