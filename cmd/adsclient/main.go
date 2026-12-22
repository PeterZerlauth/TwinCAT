// Command adsclient is a small command-line ADS client: it dials the AMS
// router on the same machine (127.0.0.1:48898), opens a local AMS port and
// runs one command against a target device, then exits.
//
// There is no config file (mirroring cmd/adsserver): everything is flags —
// the router address (-gateway), the target device's AMS port (-port) and
// the per-request timeout (-timeout) — plus one subcommand:
//
//	adsclient read NAME              read a symbol, print its value
//	adsclient write NAME VALUE       write a value to a symbol
//	adsclient info NAME              print symbol details (type, size, handle)
//	adsclient list                   list every symbol on the target
//	adsclient state                  print the target's ADS/device state
//	adsclient setstate ADS DEV       set the target's state
//	adsclient deviceinfo             print the target's name and version
//
// Values are parsed and formatted according to the symbol's ADS data type
// (BOOL, SINT, INT, DINT, LINT, BYTE, WORD, DWORD, LWORD, REAL, LREAL);
// writing STRING/WSTRING symbols is not supported yet (no wire encoder).
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

const (
	// defaultGateway is the AMS router on this machine; client.Dial
	// appends the router port (48898) when the gateway has none.
	defaultGateway = "127.0.0.1"

	// defaultPort is the AMS port addressed when -port is not given: 851
	// is the TwinCAT 3 PLC runtime port (GO-PORT-ANALYSIS.md). The Go demo
	// server (cmd/adsserver) listens on 26000 by default, so pass
	// -port 26000 to talk to it.
	defaultPort = 851
)

func main() {
	gateway := flag.String("gateway", defaultGateway,
		"AMS router to dial (host or host:port; default port 48898)")
	port := flag.Int("port", defaultPort,
		"AMS port of the target device (851 = TwinCAT 3 PLC runtime; the Go adsserver defaults to 26000)")
	timeout := flag.Duration("timeout", client.DefaultTimeout, "per-request timeout")
	flag.Usage = usage
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	if err := mainRun(*gateway, *port, *timeout, args[0], args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "adsclient:", err)
		os.Exit(1)
	}
}

// usage prints the command overview and the flag defaults.
func usage() {
	fmt.Fprint(os.Stderr, `Usage: adsclient [-gateway HOST[:PORT]] [-port N] [-timeout D] <command> [args]

Commands:
  read NAME              read a symbol, print its value
  write NAME VALUE       write a value to a symbol (typed by the symbol's data type)
  info NAME              print symbol details (type, size, handle)
  list                   list every symbol on the target
  state                  print the target's ADS/device state
  setstate ADS DEV       set the target's state (both values < 20)
  deviceinfo             print the target's device name and version

`)
	flag.PrintDefaults()
}

// mainRun dials the router, opens a port and runs one command. The target
// address is the router's NetId (learned from the OpenPort response) plus
// the requested AMS port: the router forwards the frame to whichever
// server registered that port.
func mainRun(gateway string, port int, timeout time.Duration, cmd string, args []string) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port out of range: %d", port)
	}
	c, err := client.DialTimeout(gateway, timeout)
	if err != nil {
		return fmt.Errorf("dial %s: %w", gateway, err)
	}
	defer c.Close()
	if err := c.OpenPort(); err != nil {
		return fmt.Errorf("open port: %w", err)
	}
	dst := ads.Addr{NetId: c.LocalAddr().NetId, Port: uint16(port)}
	return run(c, dst, cmd, args)
}

// run executes one subcommand against dst.
func run(c *client.Client, dst ads.Addr, cmd string, args []string) error {
	switch cmd {
	case "read":
		if len(args) != 1 {
			return fmt.Errorf("read takes exactly one symbol name")
		}
		return cmdRead(c, dst, args[0])
	case "write":
		if len(args) != 2 {
			return fmt.Errorf("write takes a symbol name and a value")
		}
		return cmdWrite(c, dst, args[0], args[1])
	case "info":
		if len(args) != 1 {
			return fmt.Errorf("info takes exactly one symbol name")
		}
		return cmdInfo(c, dst, args[0])
	case "list":
		if len(args) != 0 {
			return fmt.Errorf("list takes no arguments")
		}
		return cmdList(c, dst)
	case "state":
		if len(args) != 0 {
			return fmt.Errorf("state takes no arguments")
		}
		return cmdState(c, dst)
	case "setstate":
		if len(args) != 2 {
			return fmt.Errorf("setstate takes an ADS state and a device state")
		}
		return cmdSetState(c, dst, args[0], args[1])
	case "deviceinfo":
		if len(args) != 0 {
			return fmt.Errorf("deviceinfo takes no arguments")
		}
		return cmdDeviceInfo(c, dst)
	default:
		return fmt.Errorf("unknown command %q (run with -h for usage)", cmd)
	}
}

// cmdRead prints the decoded value of one symbol.
func cmdRead(c *client.Client, dst ads.Addr, name string) error {
	v, err := c.ReadTyped(dst, name)
	if err != nil {
		return err
	}
	fmt.Println(formatValue(v))
	return nil
}

// cmdWrite parses the value according to the symbol's data type and writes
// it. The symbol info is resolved twice (here for the type, inside
// WriteValue for the handle), but the client caches both lookups, so the
// second one is free.
func cmdWrite(c *client.Client, dst ads.Addr, name, value string) error {
	entry, err := c.SymbolInfo(dst, name)
	if err != nil {
		return err
	}
	v, err := parseValue(entry.DataType, value)
	if err != nil {
		return err
	}
	if err := c.WriteValue(dst, name, v); err != nil {
		return err
	}
	fmt.Printf("wrote %s to %s\n", value, name)
	return nil
}

// cmdInfo prints the symbol's entry as the server reports it.
func cmdInfo(c *client.Client, dst ads.Addr, name string) error {
	entry, err := c.SymbolInfo(dst, name)
	if err != nil {
		return err
	}
	fmt.Printf("name:   %s\n", entry.Name)
	fmt.Printf("handle: %d\n", entry.IOffset)
	fmt.Printf("type:   %s (0x%02X)\n", dataTypeName(entry.DataType), entry.DataType)
	fmt.Printf("size:   %d\n", entry.Size)
	return nil
}

// cmdList prints one line per symbol: handle, name, type, size.
func cmdList(c *client.Client, dst ads.Addr) error {
	entries, err := c.ListSymbols(dst)
	if err != nil {
		return err
	}
	for _, e := range entries {
		fmt.Printf("%6d  %-24s  %-6s  %d\n", e.IOffset, e.Name, dataTypeName(e.DataType), e.Size)
	}
	return nil
}

// cmdState prints the target's ADS and device state.
func cmdState(c *client.Client, dst ads.Addr) error {
	st, err := c.GetState(dst)
	if err != nil {
		return err
	}
	fmt.Printf("ADS state:    %d\n", st.AdsState)
	fmt.Printf("Device state: %d\n", st.DevState)
	return nil
}

// cmdSetState stores a new state pair on the target.
func cmdSetState(c *client.Client, dst ads.Addr, adsState, devState string) error {
	a, err := strconv.ParseUint(adsState, 10, 16)
	if err != nil {
		return fmt.Errorf("parse ADS state %q: %w", adsState, err)
	}
	d, err := strconv.ParseUint(devState, 10, 16)
	if err != nil {
		return fmt.Errorf("parse device state %q: %w", devState, err)
	}
	if err := c.SetState(dst, uint16(a), uint16(d)); err != nil {
		return err
	}
	fmt.Printf("state set to %d/%d\n", a, d)
	return nil
}

// cmdDeviceInfo prints the target's name and version triplet.
func cmdDeviceInfo(c *client.Client, dst ads.Addr) error {
	info, err := c.ReadDeviceInfo(dst)
	if err != nil {
		return err
	}
	fmt.Printf("device:  %s\n", info.Name)
	fmt.Printf("version: %d.%d\n", info.Version, info.Revision)
	fmt.Printf("build:   %d\n", info.Build)
	return nil
}

// dataTypeName renders an ADS data type code as the TwinCAT type name.
func dataTypeName(dt uint32) string {
	switch dt {
	case ads.DTVoid:
		return "VOID"
	case ads.DTInt:
		return "INT"
	case ads.DTDInt:
		return "DINT"
	case ads.DTReal:
		return "REAL"
	case ads.DTLReal:
		return "LREAL"
	case ads.DTSInt:
		return "SINT"
	case ads.DTByte:
		return "BYTE"
	case ads.DTWord:
		return "WORD"
	case ads.DTDWord:
		return "DWORD"
	case ads.DTLInt:
		return "LINT"
	case ads.DTLWord:
		return "LWORD"
	case ads.DTString:
		return "STRING"
	case ads.DTWString:
		return "WSTRING"
	case ads.DTBool:
		return "BOOL"
	case ads.DTBigType:
		return "BIGTYPE"
	default:
		return fmt.Sprintf("0x%02X", dt)
	}
}

// parseValue converts a command-line value string into the Go value that
// ads.EncodeValue expects for the given ADS data type.
func parseValue(dt uint32, s string) (any, error) {
	switch dt {
	case ads.DTBool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return nil, fmt.Errorf("parse %q as BOOL: %w", s, err)
		}
		return b, nil
	case ads.DTSInt:
		n, err := strconv.ParseInt(s, 10, 8)
		if err != nil {
			return nil, fmt.Errorf("parse %q as SINT: %w", s, err)
		}
		return int8(n), nil
	case ads.DTInt:
		n, err := strconv.ParseInt(s, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("parse %q as INT: %w", s, err)
		}
		return int16(n), nil
	case ads.DTDInt:
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("parse %q as DINT: %w", s, err)
		}
		return int32(n), nil
	case ads.DTLInt:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse %q as LINT: %w", s, err)
		}
		return n, nil
	case ads.DTByte:
		n, err := strconv.ParseUint(s, 10, 8)
		if err != nil {
			return nil, fmt.Errorf("parse %q as BYTE: %w", s, err)
		}
		return uint8(n), nil
	case ads.DTWord:
		n, err := strconv.ParseUint(s, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("parse %q as WORD: %w", s, err)
		}
		return uint16(n), nil
	case ads.DTDWord:
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("parse %q as DWORD: %w", s, err)
		}
		return uint32(n), nil
	case ads.DTLWord:
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse %q as LWORD: %w", s, err)
		}
		return n, nil
	case ads.DTReal:
		f, err := strconv.ParseFloat(s, 32)
		if err != nil {
			return nil, fmt.Errorf("parse %q as REAL: %w", s, err)
		}
		return float32(f), nil
	case ads.DTLReal:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("parse %q as LREAL: %w", s, err)
		}
		return f, nil
	default:
		return nil, fmt.Errorf("writing %s symbols is not supported", dataTypeName(dt))
	}
}

// formatValue renders a value decoded by ads.DecodeValue for display.
func formatValue(v any) string {
	switch n := v.(type) {
	case bool:
		return strconv.FormatBool(n)
	case int8:
		return strconv.FormatInt(int64(n), 10)
	case int16:
		return strconv.FormatInt(int64(n), 10)
	case int32:
		return strconv.FormatInt(int64(n), 10)
	case int64:
		return strconv.FormatInt(n, 10)
	case uint8:
		return strconv.FormatUint(uint64(n), 10)
	case uint16:
		return strconv.FormatUint(uint64(n), 10)
	case uint32:
		return strconv.FormatUint(uint64(n), 10)
	case uint64:
		return strconv.FormatUint(n, 10)
	case float32:
		return strconv.FormatFloat(float64(n), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(n, 'g', -1, 64)
	default:
		return fmt.Sprintf("%v", v)
	}
}
