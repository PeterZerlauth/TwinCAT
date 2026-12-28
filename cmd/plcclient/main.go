// Command plcclient is a manual ADS client for talking
// to a real PLC: read, write, state, notifications.
package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

func main() {
	netID := flag.String("netid", ads.NetIdLocalhost.String(),
		"PLC AMS NetId (6-dot decimal; 'localhost' = 127.0.0.1.1.1)")
	router := flag.String("router", "127.0.0.1:48898", "router TCP address")
	port := flag.Uint("port", 851, "target AMS port (TC2 runtime: 801)")
	symbol := flag.String("symbol", "MAIN.byByte", "target symbol name")
	cycle := flag.Duration("cycle", 200*time.Millisecond, "notify cycle / watch poll interval")
	runFor := flag.Duration("for", 0, "stop after this long; 0 = Ctrl-C")
	flag.Usage = usage
	os.Args = append([]string{os.Args[0]}, reorderKnown(os.Args[1:])...)
	flag.Parse()

	if flag.NArg() == 0 {
		usage()
		os.Exit(2)
	}
	if *port > 65535 {
		die("port %d out of range", *port)
	}
	target := netIDTarget(*netID)
	if target == "" {
		die("-netid is empty")
	}

	c, err := client.Dial(*router)
	if err != nil {
		die("dial router: %v", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Connect(target, uint16(*port)); err != nil {
		die("connect %s port %d: %v", target, *port, err)
	}

	args := flag.Args()
	switch args[0] {
	case "state":
		cmdState(c)
	case "deviceinfo":
		cmdDeviceInfo(c)
	case "info":
		cmdInfo(c, *symbol)
	case "list":
		cmdList(c)
	case "read":
		cmdRead(c, *symbol)
	case "write":
		cmdWrite(c, *symbol, args)
	case "watch":
		cmdWatch(c, *symbol, *cycle, *runFor)
	case "notify":
		cmdNotify(c, *symbol, *cycle, *runFor)
	default:
		fmt.Fprintf(os.Stderr, "plcclient: unknown command %q\n", args[0])
		usage()
		os.Exit(2)
	}
}

// cmdState prints the target's ADS and device state.
func cmdState(c *client.Client) {
	st, err := c.ReadState()
	if err != nil {
		die("read state: %v", err)
	}
	fmt.Printf("ADS state: %d, device state: %d\n", st.AdsState, st.DevState)
}

// cmdDeviceInfo prints the target device identity.
func cmdDeviceInfo(c *client.Client) {
	di, err := c.ReadDeviceInfo()
	if err != nil {
		die("read device info: %v", err)
	}
	fmt.Printf("name %q, version %d.%d.%d\n",
		di.Name, di.Version, di.Revision, di.Build)
}

// cmdInfo prints one symbol's type, size, and handle.
func cmdInfo(c *client.Client, name string) {
	e, err := c.ReadSymbol(name)
	if err != nil {
		die("symbol info: %v", err)
	}
	fmt.Printf("name   %s\n", e.Name)
	fmt.Printf("type   %s (%s)\n", e.Type, ads.DataTypeName(e.DataType))
	fmt.Printf("size   %d bytes\n", e.Size)
	fmt.Printf("handle 0x%08X\n", e.IOffset)
	fmt.Printf("flags  0x%08X\n", e.Flags)
}

// cmdList prints every symbol the target uploads.
func cmdList(c *client.Client) {
	entries, err := c.ListSymbols()
	if err != nil {
		die("list symbols: %v", err)
	}
	for _, e := range entries {
		fmt.Printf("%-40s %-10s %d B\n", e.Name, e.Type, e.Size)
	}
	fmt.Printf("%d symbols\n", len(entries))
}

// cmdRead reads -symbol with the typed decode.
func cmdRead(c *client.Client, name string) {
	v, err := c.ReadAny(name)
	if err != nil {
		die("read %s: %v", name, err)
	}
	fmt.Println(valueString(v))
}

// cmdWrite coerces the CLI value to the symbol type.
func cmdWrite(c *client.Client, name string, args []string) {
	if len(args) < 2 {
		die("write needs a value")
	}
	e, err := c.ReadSymbol(name)
	if err != nil {
		die("symbol info: %v", err)
	}
	v, err := parseValue(e.DataType, args[1])
	if err != nil {
		die("value for %s: %v", ads.DataTypeName(e.DataType), err)
	}
	if err := c.WriteAny(name, v); err != nil {
		die("write %s: %v", name, err)
	}
	fmt.Printf("wrote %s to %s\n", args[1], name)
}

// cmdWatch poll-reads on an interval until the context ends.
func cmdWatch(c *client.Client, name string, every, limit time.Duration) {
	if every <= 0 {
		every = 200 * time.Millisecond
	}
	ctx, cancel := runCtx(limit)
	defer cancel()
	tick := time.NewTicker(every)
	defer tick.Stop()
	fmt.Printf("watching %s every %s — Ctrl-C to stop\n", name, every)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			v, err := c.ReadAny(name)
			if err != nil {
				fmt.Println("read:", err)
				continue
			}
			fmt.Printf("%s %s\n", time.Now().Format("15:04:05.000"), valueString(v))
		}
	}
}

// cmdNotify streams cycle samples until the context ends.
func cmdNotify(c *client.Client, name string, cycle, limit time.Duration) {
	if cycle <= 0 {
		cycle = 200 * time.Millisecond
	}
	ctx, cancel := runCtx(limit)
	defer cancel()
	h, ch, err := c.AddNotification(name, ads.TransServerCycle, cycle)
	if err != nil {
		die("add notification: %v", err)
	}
	defer func() { _ = c.DeleteNotification(h) }()
	fmt.Printf("notifications on %s (hNotify %d, cycle %s) — Ctrl-C to stop\n",
		name, h, cycle)
	for {
		select {
		case <-ctx.Done():
			return
		case s, ok := <-ch:
			if !ok {
				return
			}
			fmt.Printf("%s hNotify %d, %d bytes: %s\n",
				time.Now().Format("15:04:05.000"), s.Handle,
				len(s.Value), hex.EncodeToString(s.Value))
		}
	}
}

// runCtx ties the run limit to Ctrl-C.
func runCtx(limit time.Duration) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	if limit <= 0 {
		return ctx, stop
	}
	ctx2, cancel2 := context.WithTimeout(ctx, limit)
	return ctx2, func() { cancel2(); stop() }
}

// parseValue coerces a CLI string to the symbol's type.
func parseValue(dt uint32, s string) (any, error) {
	switch dt {
	case ads.DTBool:
		switch strings.ToLower(s) {
		case "true", "1", "yes":
			return true, nil
		case "false", "0", "no":
			return false, nil
		}
		return nil, fmt.Errorf("want true/false")
	case ads.DTString, ads.DTWString:
		return s, nil
	case ads.DTBigType:
		return parseHex(s)
	case ads.DTReal:
		f, err := strconv.ParseFloat(s, 32)
		if err != nil {
			return nil, fmt.Errorf("want a number")
		}
		return float32(f), nil
	case ads.DTLReal:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("want a number")
		}
		return f, nil
	case ads.DTLInt:
		n, err := strconv.ParseInt(s, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("want a number")
		}
		return n, nil
	case ads.DTLWord:
		u, err := strconv.ParseUint(s, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("want a non-negative number")
		}
		return u, nil
	}
	// Integer family; EncodeValue range-checks the int.
	n, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		return nil, fmt.Errorf("want a number")
	}
	return int(n), nil
}

// parseHex decodes 0x-prefixed or bare hex byte strings.
func parseHex(s string) ([]byte, error) {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("hex needs an even digit count")
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("bad hex: %v", err)
	}
	return b, nil
}

// valueString renders a decoded value; bytes go hex.
func valueString(v any) string {
	if b, ok := v.([]byte); ok {
		return hex.EncodeToString(b)
	}
	return fmt.Sprintf("%v", v)
}

// die prints the error and exits nonzero.
func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "plcclient: "+format+"\n", args...)
	os.Exit(1)
}

// knownFlags are the flags reorderKnown recognizes.
var knownFlags = map[string]bool{
	"-netid":  true,
	"-router": true,
	"-port":   true,
	"-symbol": true,
	"-cycle":  true,
	"-for":    true,
}

// knownFlagName strips "=value" and reports whether the
// token names one of this tool's flags.
func knownFlagName(a string) bool {
	if j := strings.Index(a, "="); j >= 0 {
		a = a[:j]
	}
	return knownFlags[a]
}

// takeFlag appends args[i] and its value (if any) to out
// and returns the index of the last token consumed.
func takeFlag(args []string, i int, out *[]string) int {
	*out = append(*out, args[i])
	if strings.Contains(args[i], "=") || i+1 >= len(args) {
		return i
	}
	*out = append(*out, args[i+1])
	return i + 1
}

// reorderKnown moves known flags before the command word,
// so "watch -for 1s" works like "-for 1s watch".
func reorderKnown(args []string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		if knownFlagName(args[i]) {
			i = takeFlag(args, i, &flags)
			continue
		}
		rest = append(rest, args[i])
	}
	out := make([]string, 0, len(args))
	out = append(out, flags...)
	return append(out, rest...)
}

// netIDTarget maps the "localhost" alias to the
// local-machine NetId 127.0.0.1.1.1.
func netIDTarget(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "localhost") {
		return ads.NetIdLocalhost.String()
	}
	return s
}

func usage() {
	fmt.Fprintf(os.Stderr, `usage: plcclient [-netid <ams-netid>] [flags] <command>

Flags may also follow the command word, e.g.
"plcclient watch -for 5s".

flags:
  -netid    PLC AMS NetId (default 127.0.0.1.1.1;
            "localhost" is accepted as an alias)
  -router   router TCP address (default 127.0.0.1:48898)
  -port     target AMS port (default 851 = TC3 PLC;
            TwinCAT 2 runtime uses 801)
  -symbol   target symbol (default MAIN.byByte)
  -cycle    notify cycle / watch poll interval (default 200ms)
  -for      stop after this long (default: Ctrl-C)

commands:
  state              ADS + device state
  deviceinfo         device identity
  info               symbol type, size, handle
  list               all symbols
  read               typed read of -symbol
  write <value>      typed write (bool/int/float/string/0xhex)
  watch              poll-read on an interval
  notify             cycle notifications
`)
}
