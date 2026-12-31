// Command client is the ADS demo client: it dials an
// AMS router, binds a target device, and either runs
// the small read/write demo or dumps the whole symbol
// table and data type registry of the target.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func main() {
	routerAddr := flag.String("router", "127.0.0.1:48898",
		"AMS router address (host or host:port)")
	netID := flag.String("netid", "127.0.0.1.1.1",
		"target AMS NetId")
	port := flag.Uint("port", 26000, "target AMS port")
	dump := flag.Bool("dump", false,
		"list all symbols and data types, read values")
	flag.Parse()

	if *port > 65535 {
		exitf("port %d out of range", *port)
	}

	c, err := client.Dial(*routerAddr)
	if err != nil {
		exitf("dial router %s: %v", *routerAddr, err)
	}
	defer func() { _ = c.Close() }()

	if err := c.Connect(*netID, uint16(*port)); err != nil {
		exitf("connect %s port %d: %v", *netID, *port, err)
	}
	fmt.Printf("connected to %s port %d via %s\n",
		*netID, *port, *routerAddr)

	if *dump {
		dumpAll(c)
		return
	}
	demoReadWrite(c)
}

// demoReadWrite runs the classic sample-symbol demo:
// read, write, and read back MAIN.byByte.
func demoReadWrite(c *client.Client) {
	value, err := c.ReadAny("MAIN.byByte")
	if err != nil {
		exitf("read MAIN.byByte: %v", err)
	}
	fmt.Println("read:", value)

	if err := c.WriteAny("MAIN.byByte", uint8(42)); err != nil {
		exitf("write MAIN.byByte: %v", err)
	}
	fmt.Println("wrote 42 to MAIN.byByte")
}

// dumpAll prints device info, state, the whole symbol
// table with values, and all named data types.
func dumpAll(c *client.Client) {
	printDeviceInfo(c)
	printDeviceState(c)
	printSymbols(c)
	printDataTypes(c)
}

// printDeviceInfo shows the target's device identity.
func printDeviceInfo(c *client.Client) {
	di, err := c.ReadDeviceInfo()
	if err != nil {
		fmt.Fprintf(os.Stderr, "device info: %v\n", err)
		return
	}
	fmt.Printf("device: %s v%d.%d build %d\n",
		di.Name, di.Version, di.Revision, di.Build)
}

// printDeviceState shows the target's ADS/device state.
func printDeviceState(c *client.Client) {
	st, err := c.ReadState()
	if err != nil {
		fmt.Fprintf(os.Stderr, "state: %v\n", err)
		return
	}
	fmt.Printf("state: ads=%d dev=%d\n", st.AdsState, st.DevState)
}

// printSymbols lists the symbol table and reads every
// value; read errors are shown inline, never fatal.
func printSymbols(c *client.Client) {
	entries, err := c.ListSymbols()
	if err != nil {
		fmt.Fprintf(os.Stderr, "symbol upload: %v\n", err)
		return
	}
	fmt.Printf("\nsymbols (%d):\n", len(entries))
	for i := range entries {
		printSymbolLine(c, &entries[i])
	}
}

// printSymbolLine prints one symbol: name, type, size,
// and its current value (or the read error).
func printSymbolLine(c *client.Client, e *symbol.SymbolEntry) {
	value, err := c.ReadAny(e.Name)
	if err != nil {
		fmt.Printf("  %-40s %-20s size=%-6d <read error: %v>\n",
			e.Name, symbolTypeName(e), e.Size, err)
		return
	}
	fmt.Printf("  %-40s %-20s size=%-6d %s\n",
		e.Name, symbolTypeName(e), e.Size, shortValue(value))
}

// symbolTypeName renders a symbol's type: the PLC type
// name when present, else the base data type code.
func symbolTypeName(e *symbol.SymbolEntry) string {
	if e.Type != "" {
		return e.Type
	}
	return symbol.DataTypeName(e.DataType)
}

// shortValue formats v, truncating long renderings so
// big arrays do not flood the terminal.
func shortValue(v any) string {
	s := fmt.Sprintf("%v", v)
	if len(s) > 72 {
		s = s[:69] + "..."
	}
	return s
}

// printDataTypes lists the target's named PLC data
// types as an indented tree.
func printDataTypes(c *client.Client) {
	entries, err := c.ListDataTypes()
	if err != nil {
		fmt.Fprintf(os.Stderr, "data type upload: %v\n", err)
		return
	}
	fmt.Printf("\ndata types (%d):\n", len(entries))
	for i := range entries {
		printDataType(&entries[i], 1)
	}
}

// printDataType prints one data type line and recurses
// into its sub-entries (struct fields, array elements).
func printDataType(e *symbol.DataTypeEntry, depth int) {
	indent := strings.Repeat("  ", depth)
	extra := ""
	if len(e.ArrayDim) > 0 {
		extra = " " + formatArrayDim(e.ArrayDim)
	}
	fmt.Printf("%s%s: %s (size=%d, base=%s%s)\n",
		indent, e.Name, e.TypeName, e.Size,
		symbol.DataTypeName(e.BaseTypeId), extra)
	printEnumValues(e, indent)
	for i := range e.SubEntries {
		printDataType(&e.SubEntries[i], depth+1)
	}
}

// formatArrayDim renders array dimensions, e.g.
// "ARRAY[0..9, 0..3]".
func formatArrayDim(dims []symbol.DataTypeArrayDim) string {
	parts := make([]string, 0, len(dims))
	for _, d := range dims {
		parts = append(parts, fmt.Sprintf("%d..%d",
			d.LowerBound, d.LowerBound+d.Elements-1))
	}
	return "ARRAY[" + strings.Join(parts, ", ") + "]"
}

// printEnumValues prints an enum type's enumerators,
// one per line, with their decoded images.
func printEnumValues(e *symbol.DataTypeEntry, indent string) {
	for _, v := range e.EnumValues {
		fmt.Printf("%s  = %s (%s)\n", indent, v.Name,
			formatEnumImage(v.Value))
	}
}

// formatEnumImage renders an enum value image: signed
// integers up to 8 bytes, hex bytes beyond.
func formatEnumImage(b []byte) string {
	if len(b) == 0 || len(b) > 8 {
		return fmt.Sprintf("% X", b)
	}
	var u uint64
	for i := len(b) - 1; i >= 0; i-- {
		u = u<<8 | uint64(b[i])
	}
	shift := 64 - 8*uint(len(b))
	return fmt.Sprintf("%d", int64(u<<shift)>>shift)
}

// exitf prints an error to stderr and exits 1.
func exitf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
