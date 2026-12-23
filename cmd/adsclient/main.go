// Command adsclient is a small command-line ADS client: it dials the AMS
// router on the same machine (127.0.0.1:48898), opens a local AMS port and
// runs one command against a target device, then exits.
//
// There is no config file (mirroring cmd/adsserver): the AMS router is
// always the one on this machine (127.0.0.1:48898, client.NewClient's
// default) and requests use the default 5s timeout; the only flag is the
// target device's AMS port (-port), plus one subcommand:
//
//	adsclient read NAME              read a symbol, print its value
//	adsclient write NAME VALUE       write a value to a symbol
//	adsclient info NAME              print symbol details (type, size, handle)
//	adsclient list                   list every symbol on the target
//	adsclient datatypes              list the data types the symbols use
//	adsclient state                  print the target's ADS/device state
//	adsclient setstate ADS DEV       set the target's state
//	adsclient deviceinfo             print the target's name and version
//
// Values are parsed and formatted according to the symbol's ADS data type
// (BOOL, SINT, INT, DINT, LINT, BYTE, WORD, DWORD, LWORD, REAL, LREAL,
// STRING, WSTRING, BIGTYPE). PLC strings are fixed-size NUL-terminated
// buffers: read prints the text up to the NUL, write encodes the text into
// the symbol's buffer and rejects text that does not fit. BIGTYPE (struct/
// array/user-defined) values are raw little-endian memory images, given
// and printed as hex bytes ("01 02 ff").
//
// The target device is addressed under the router's own AMS NetId (learned
// when the local port opens — the identity every server on this machine
// registers under) plus the requested port, so no NetId flag is needed
// either.
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// defaultPort is the AMS port addressed when -port is not given: 25000
// starts the CUSTOMER port range. The Go demo server (cmd/adsserver)
// listens on 26000 and a TwinCAT 3 PLC runtime on 851, so pass -port
// accordingly.
const defaultPort = 25000

func main() {
	port := flag.Int("port", defaultPort,
		"AMS port of the target device (851 = TwinCAT 3 PLC runtime, 26000 = the Go adsserver demo)")
	flag.Usage = usage
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	if err := mainRun(*port, args[0], args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "adsclient:", err)
		os.Exit(1)
	}
}

// usage prints the command overview and the flag defaults.
func usage() {
	fmt.Fprint(os.Stderr, `Usage: adsclient [-port N] <command> [args]

Commands:
  read NAME              read a symbol, print its value
  write NAME VALUE       write a value to a symbol (typed by the symbol's data type)
  info NAME              print symbol details (type, size, handle)
  list                   list every symbol on the target
  datatypes              list the distinct data types the symbols use
  state                  print the target's ADS/device state
  setstate ADS DEV       set the target's state (both values 0-19)
  deviceinfo             print the target's device name and version

`)
	flag.PrintDefaults()
}

// mainRun creates an unconnected client and binds the target device through
// the localhost router (Connect dials it, opens a local port and learns the
// router's NetId), then runs one command against the device.
func mainRun(port int, cmd string, args []string) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port out of range: %d", port)
	}
	// Validate the command line before any network activity: a typo, a
	// missing argument or a bad setstate value must fail fast instead of
	// after a successful dial.
	execute, err := resolveCommand(cmd, args)
	if err != nil {
		return err
	}
	c := client.NewClient()
	defer c.Close()
	// Connect dials the local router (127.0.0.1:48898) and opens a client
	// port. The empty NetId binds the target to the router's own NetId —
	// where local servers register — plus the requested port; the router
	// forwards the frame to whichever server registered that port.
	if err := c.Connect("", uint16(port)); err != nil {
		return fmt.Errorf("connect target: %w", err)
	}
	return execute(c)
}

// resolveCommand validates one subcommand invocation and returns the
// function that runs it. Every command-line error — unknown command, wrong
// argument count, malformed or out-of-range setstate values — surfaces
// here, before mainRun dials the router.
func resolveCommand(cmd string, args []string) (func(*client.Client) error, error) {
	switch cmd {
	case "read":
		if len(args) != 1 {
			return nil, fmt.Errorf("read takes exactly one symbol name")
		}
		return func(c *client.Client) error { return cmdRead(c, args[0]) }, nil
	case "write":
		if len(args) != 2 {
			return nil, fmt.Errorf("write takes a symbol name and a value")
		}
		return func(c *client.Client) error { return cmdWrite(c, args[0], args[1]) }, nil
	case "info":
		if len(args) != 1 {
			return nil, fmt.Errorf("info takes exactly one symbol name")
		}
		return func(c *client.Client) error { return cmdInfo(c, args[0]) }, nil
	case "list":
		if len(args) != 0 {
			return nil, fmt.Errorf("list takes no arguments")
		}
		return func(c *client.Client) error { return cmdList(c) }, nil
	case "datatypes":
		if len(args) != 0 {
			return nil, fmt.Errorf("datatypes takes no arguments")
		}
		return func(c *client.Client) error { return cmdDataTypes(c) }, nil
	case "state":
		if len(args) != 0 {
			return nil, fmt.Errorf("state takes no arguments")
		}
		return func(c *client.Client) error { return cmdState(c) }, nil
	case "setstate":
		if len(args) != 2 {
			return nil, fmt.Errorf("setstate takes an ADS state and a device state")
		}
		a, err := parseState("ADS", args[0])
		if err != nil {
			return nil, err
		}
		d, err := parseState("device", args[1])
		if err != nil {
			return nil, err
		}
		st := client.State{AdsState: a, DevState: d}
		return func(c *client.Client) error { return cmdSetState(c, st) }, nil
	case "deviceinfo":
		if len(args) != 0 {
			return nil, fmt.Errorf("deviceinfo takes no arguments")
		}
		return func(c *client.Client) error { return cmdDeviceInfo(c) }, nil
	default:
		return nil, fmt.Errorf("unknown command %q (run with -h for usage)", cmd)
	}
}

// parseState parses one setstate argument: a state number in the range the
// protocol defines (0-19, AdsDef.h: ADSSTATE_MAXSTATES). The server
// rejects anything above 19 with ErrDeviceInvalidParam, so the CLI fails
// with the same boundary before sending anything.
func parseState(which, s string) (uint16, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("parse %s state %q: %w", which, s, err)
	}
	if n > 19 {
		return 0, fmt.Errorf("%s state %d out of range: valid states are 0-19", which, n)
	}
	return uint16(n), nil
}

// cmdRead prints the decoded value of one symbol.
func cmdRead(c *client.Client, name string) error {
	v, err := c.Read(name)
	if err != nil {
		return err
	}
	fmt.Println(formatValue(v))
	return nil
}

// cmdWrite parses the value according to the symbol's data type and writes
// it. The symbol info is resolved twice (here for the type, inside Write
// for the handle), but the client caches both lookups, so the second one
// is free.
func cmdWrite(c *client.Client, name, value string) error {
	entry, err := c.SymbolInfo(name)
	if err != nil {
		return err
	}
	v, err := parseValue(entry.DataType, value)
	if err != nil {
		return err
	}
	if err := c.Write(name, v); err != nil {
		return err
	}
	fmt.Printf("wrote %s to %s\n", value, name)
	return nil
}

// cmdInfo prints the symbol's entry as the server reports it.
func cmdInfo(c *client.Client, name string) error {
	entry, err := c.SymbolInfo(name)
	if err != nil {
		return err
	}
	fmt.Printf("name:   %s\n", entry.Name)
	fmt.Printf("handle: %d\n", entry.IOffset)
	fmt.Printf("type:   %s (0x%02X)\n", ads.DataTypeName(entry.DataType), entry.DataType)
	fmt.Printf("size:   %d\n", entry.Size)
	return nil
}

// cmdList prints one line per symbol: handle, name, type, size.
func cmdList(c *client.Client) error {
	entries, err := c.ListSymbols()
	if err != nil {
		return err
	}
	for _, e := range entries {
		fmt.Printf("%6d  %-24s  %-6s  %d\n", e.IOffset, e.Name, ads.DataTypeName(e.DataType), e.Size)
	}
	return nil
}

// cmdDataTypes prints the distinct data type codes the target's symbol
// table uses, with their TwinCAT type names.
func cmdDataTypes(c *client.Client) error {
	types, err := c.DataTypes()
	if err != nil {
		return err
	}
	for _, dt := range types {
		fmt.Printf("0x%02X  %s\n", dt, ads.DataTypeName(dt))
	}
	return nil
}

// cmdState prints the target's ADS and device state.
func cmdState(c *client.Client) error {
	st, err := c.GetState()
	if err != nil {
		return err
	}
	fmt.Printf("ADS state:    %d\n", st.AdsState)
	fmt.Printf("Device state: %d\n", st.DevState)
	return nil
}

// cmdSetState stores a new state pair on the target. Both values were
// validated by parseState (0-19) before the dial.
func cmdSetState(c *client.Client, st client.State) error {
	if err := c.SetState(st); err != nil {
		return err
	}
	fmt.Printf("state set to %d/%d\n", st.AdsState, st.DevState)
	return nil
}

// cmdDeviceInfo prints the target's name and version triplet.
func cmdDeviceInfo(c *client.Client) error {
	info, err := c.ReadDeviceInfo()
	if err != nil {
		return err
	}
	fmt.Printf("device:  %s\n", info.Name)
	fmt.Printf("version: %d.%d\n", info.Version, info.Revision)
	fmt.Printf("build:   %d\n", info.Build)
	return nil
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
	case ads.DTString, ads.DTWString:
		// PLC strings: the text goes through as a Go string; Write
		// encodes it into the symbol's NUL-terminated buffer and rejects
		// text that does not fit the declared size.
		return s, nil
	case ads.DTBigType:
		// BIGTYPE (struct/array/user-defined): the value IS its raw
		// little-endian memory image — supply it as hex bytes, e.g.
		// "01 02 ff" or "0x01,0x02,0xff" (separators optional).
		var out []byte
		for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
			return r == ' ' || r == '\t' || r == ':' || r == ',' || r == '-'
		}) {
			tok = strings.TrimPrefix(strings.TrimPrefix(tok, "0x"), "0X")
			b, err := hex.DecodeString(tok)
			if err != nil || len(b) == 0 {
				return nil, fmt.Errorf("parse %q as BIGTYPE: want hex bytes like \"01 02 ff\"", s)
			}
			out = append(out, b...)
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("parse %q as BIGTYPE: want at least one hex byte", s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("writing %s symbols is not supported", ads.DataTypeName(dt))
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
	case string:
		// STRING/WSTRING symbols decode to their text (NUL-terminated
		// buffer, see ads/plcstring.go) — print it as-is.
		return n
	case []byte:
		// BIGTYPE symbols decode to their raw memory image
		// (ads.DecodeValue) — print it as hex.
		return hex.EncodeToString(n)
	default:
		return fmt.Sprintf("%v", v)
	}
}
