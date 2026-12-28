// SPDX-License-Identifier: MIT
//
// Sweep — the C# measurement loop: one cell per (command, size,
// concurrency); warmup window discarded, then the measured window.
// Mirrors the Go sweep's worker model (one connection per worker).
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.Extensions.Configuration;
using Microsoft.Extensions.Logging;
using TwinCAT.Ads;

namespace BenchCs
{
    /// <summary>One measured cell of the sweep.</summary>
    public sealed class CellResult
    {
        public string Command = "";
        public int Size;
        public int Conc;
        public double OpsPerSec;
        public double P50us;
        public double P99us;
        public int Errors;
        public string FirstError = "";
    }

    /// <summary>Shared stack settings handed to every worker.</summary>
    public sealed class Stack
    {
        public IConfiguration Config = null!;
        public ILoggerFactory Loggers = null!;
        public ushort ServerPort;
        public NotificationSettings NotifySettings = new NotificationSettings(AdsTransMode.Cyclic, 10, 1000);
        public NotificationSettings PushSettings = new NotificationSettings(AdsTransMode.Cyclic, 1, 1000);
    }

    public static class Sweep
    {
        /// <summary>Runs one request/response cell across conc workers.</summary>
        public static CellResult MeasureOps(string command, int size, int conc,
            TimeSpan warmup, TimeSpan measured, Stack stack,
            Func<AdsConnection, Action> factory)
        {
            var res = new CellResult { Command = command, Size = size, Conc = conc };
            var workers = new List<Worker>();
            for (int i = 0; i < conc; i++)
            {
                Worker? w = NewWorker(stack);
                if (w == null)
                {
                    res.Errors++;
                    continue;
                }
                w.Op = factory(w.Conn);
                workers.Add(w);
            }
            if (workers.Count == 0) return res;

            var warm = RunPhase(workers, DateTime.UtcNow.Add(warmup), false);
            var meas = RunPhase(workers, DateTime.UtcNow.Add(measured), true);

            res.OpsPerSec = meas.Ops / measured.TotalSeconds;
            res.Errors += warm.Errs + meas.Errs;
            res.FirstError = warm.FirstError.Length > 0 ? warm.FirstError : meas.FirstError;
            meas.Latencies.Sort();
            res.P50us = Percentile(meas.Latencies, 0.50);
            res.P99us = Percentile(meas.Latencies, 0.99);

            foreach (Worker w in workers) Dispose(w);
            return res;
        }

        /// <summary>Runs one notify_push cell: workers drain pushed samples.</summary>
        public static CellResult MeasurePush(string command, int conc,
            TimeSpan warmup, TimeSpan measured, Stack stack)
        {
            var res = new CellResult { Command = command, Conc = conc };
            var workers = new List<PushWorker>();
            for (int i = 0; i < conc; i++)
            {
                PushWorker? w = NewPushWorker(stack);
                if (w == null)
                {
                    res.Errors++;
                    continue;
                }
                workers.Add(w);
            }
            if (workers.Count == 0) return res;

            var warm = RunPushPhase(workers, DateTime.UtcNow.Add(warmup), false);
            var meas = RunPushPhase(workers, DateTime.UtcNow.Add(measured), true);

            res.OpsPerSec = meas.Ops / measured.TotalSeconds;
            res.Errors += warm.Errs + meas.Errs;
            meas.Latencies.Sort();
            res.P50us = Percentile(meas.Latencies, 0.50);
            res.P99us = Percentile(meas.Latencies, 0.99);

            foreach (PushWorker w in workers) Dispose(w);
            return res;
        }

        // NewWorker dials one connection with retries, like the Go sweep.
        private static Worker? NewWorker(Stack stack)
        {
            for (int attempt = 0; attempt < 3; attempt++)
            {
                try
                {
                    var session = new AdsSession(new AmsAddress(AmsNetId.Local, stack.ServerPort),
                        SessionSettings.Default, stack.Config, stack.Loggers, null);
                    var conn = (AdsConnection)session.Connect();
                    return new Worker { Session = session, Conn = conn };
                }
                catch
                {
                    Thread.Sleep(20);
                }
            }
            return null;
        }

        // RunPhase loops every worker until the deadline; record collects latencies.
        // Workers run on dedicated threads (not the thread pool): the Go
        // sweep's goroutines map to OS-scheduled workers, and pool injection
        // delays show up as ~1s latency spikes under CPU pinning.
        private static (int Ops, int Errs, List<double> Latencies, string FirstError) RunPhase(
            List<Worker> workers, DateTime deadline, bool record)
        {
            int ops = 0, errs = 0;
            var lat = new List<double>();
            var lockObj = new object();
            var firstErr = new string[] { "" };
            var threads = workers.Select(w => new Thread(() =>
            {
                int localOps = 0, localErrs = 0;
                var localLat = new List<double>();
                var sw = new Stopwatch();
                while (DateTime.UtcNow < deadline)
                {
                    sw.Restart();
                    bool ok;
                    try { w.Op(); ok = true; }
                    catch (Exception e)
                    {
                        ok = false;
                        lock (lockObj)
                        {
                            if (firstErr[0].Length == 0) firstErr[0] = Truncate(e.ToString(), 300);
                        }
                    }
                    long ticks = sw.ElapsedTicks; // elapsed, not restarted yet
                    if (!ok) { localErrs++; continue; }
                    localOps++;
                    if (record) localLat.Add(ticks / (Stopwatch.Frequency / 1000000.0));
                }
                lock (lockObj)
                {
                    ops += localOps;
                    errs += localErrs;
                    if (record) lat.AddRange(localLat);
                }
            }) { IsBackground = true }).ToArray();
            foreach (Thread t in threads) t.Start();
            foreach (Thread t in threads) t.Join();
            return (ops, errs, lat, firstErr[0]);
        }

        // Truncate caps a diagnostic string.
        internal static string Truncate(string s, int max) =>
            s.Length <= max ? s : s.Substring(0, max);

        // Worker: one connection plus its op.
        private sealed class Worker
        {
            public AdsSession Session = null!;
            public AdsConnection Conn = null!;
            public Action Op = null!;
        }

        // PushWorker counts notification samples on one connection.
        private sealed class PushWorker
        {
            public AdsSession Session = null!;
            public AdsConnection Conn = null!;
            public uint Handle;
            public int Count;
            public List<double> Gaps = new List<double>();
            public DateTime Last;
        }

        // NewPushWorker registers a SERVERCYCLE notification and subscribes.
        private static PushWorker? NewPushWorker(Stack stack)
        {
            for (int attempt = 0; attempt < 3; attempt++)
            {
                try
                {
                    var session = new AdsSession(new AmsAddress(AmsNetId.Local, stack.ServerPort),
                        SessionSettings.Default, stack.Config, stack.Loggers, null);
                    var conn = (AdsConnection)session.Connect();
                    var w = new PushWorker { Session = session, Conn = conn };
                    // Subscribe before the ADD so no early sample is lost.
                    conn.AdsNotification += (s, e) =>
                    {
                        var now = DateTime.UtcNow;
                        Interlocked.Increment(ref w.Count);
                        if (!w.Last.Equals(default(DateTime)))
                        {
                            lock (w.Gaps) w.Gaps.Add((now - w.Last).Ticks / 10.0);
                        }
                        w.Last = now;
                    };
                    w.Handle = conn.AddDeviceNotification(BenchServer.NotifySymbol, 4, stack.PushSettings, null);
                    return w;
                }
                catch
                {
                    Thread.Sleep(20);
                }
            }
            return null;
        }

        // RunPushPhase resets per-phase counters, waits out the deadline
        // and returns the samples (and gaps, when recording) of the phase.
        private static (int Ops, int Errs, List<double> Latencies) RunPushPhase(List<PushWorker> workers, DateTime deadline, bool record)
        {
            foreach (PushWorker w in workers)
            {
                w.Count = 0;
                lock (w.Gaps) w.Gaps.Clear();
                w.Last = default;
            }
            var threads = workers.Select(w => new Thread(() =>
            {
                while (DateTime.UtcNow < deadline) Thread.Sleep(1);
            }) { IsBackground = true }).ToArray();
            foreach (Thread t in threads) t.Start();
            foreach (Thread t in threads) t.Join();
            var lat = new List<double>();
            if (record)
            {
                foreach (PushWorker w in workers)
                {
                    lock (w.Gaps) lat.AddRange(w.Gaps);
                }
            }
            return (workers.Sum(w => w.Count), 0, lat);
        }

        // Dispose closes one worker's connection.
        private static void Dispose(Worker w)
        {
            try { w.Session.Dispose(); } catch { }
        }

        // Dispose releases the notification and closes the connection.
        private static void Dispose(PushWorker w)
        {
            try { w.Conn.DeleteDeviceNotification(w.Handle); } catch { }
            try { w.Session.Dispose(); } catch { }
        }

        // Percentile returns the q-quantile of sorted data, as in Go.
        public static double Percentile(List<double> sorted, double q)
        {
            if (sorted.Count == 0) return 0;
            int idx = (int)(q * sorted.Count);
            if (idx >= sorted.Count) idx = sorted.Count - 1;
            return sorted[idx];
        }
    }
}