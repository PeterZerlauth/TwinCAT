// Command plcclient is a manual ADS client for talking
// to a real PLC: read, write, state, notifications.
package main

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

func main() {
	c := client.NewClient()
	defer c.Close()

	// 1. Connect to PLC
	if err := c.Connect("127.0.0.1.1.1", 851); err != nil {
		fmt.Printf("Connect failed: %v\n", err)
	}
	fmt.Printf("Connected to PLC\n")

	// 2. Read ADS and device state
	st, err := c.ReadState()
	if err != nil {
		fmt.Printf("Read state failed: %v\n", err)
	}
	fmt.Printf("ADS State: %d, Device State: %d\n",
		st.AdsState, st.DevState)

	// 3. List all PLC symbols
	symbols, err := c.ListSymbols()
	if err != nil {
		fmt.Printf("List symbols failed: %v\n", err)
	}

	fmt.Printf("PLC Symbols:\n")

	for _, symbol := range symbols {
		value, err := c.Read(symbol.IGroup, symbol.IOffset, symbol.Size)
		if err != nil {
			fmt.Printf("- %s: read failed: %v\n", symbol.Name, err)
			continue
		}

		fmt.Printf("- %s = %v\n", symbol.Name, value)
	}
	fmt.Printf("Total symbols: %d\n", len(symbols))

	// 4. Read array
	arr, err := c.ReadArray("MAIN.arrDint", ads.DTDInt)
	if err != nil {
		fmt.Printf("Read array failed: %v\n", err)
	}

	fmt.Printf("Array arrDint:\n")
	for i, value := range arr {
		fmt.Printf("[%d] = %v\n", i, value)
	}

	// 5. Read device information
	info, err := c.ReadDeviceInfo()
	if err != nil {
		fmt.Printf("Read device info failed: %v\n", err)
	}
	fmt.Printf("Device: %s, Version: %d.%d.%d\n",
		info.Name, info.Version, info.Revision, info.Build)

	// 6. Read symbol information
	sym, err := c.ReadSymbol("MAIN.byByte")
	if err != nil {
		fmt.Printf("Read symbol failed: %v\n", err)
	}
	fmt.Printf("Symbol: %s, Type: %s, Size: %d\n",
		sym.Name, sym.Type, sym.Size)

	// 7. Read symbol value
	value, err := c.ReadAny("MAIN.byByte")
	if err != nil {
		fmt.Printf("Read value failed: %v\n", err)
	}
	fmt.Printf("Current value: %v\n", value)

	// 8. Write symbol value
	if err := c.WriteAny("MAIN.byByte", uint8(42)); err != nil {
		fmt.Printf("Write value failed: %v\n", err)
	}
	fmt.Printf("Value written: 42\n")

	// 9. Read value again
	value, err = c.ReadAny("MAIN.byByte")
	if err != nil {
		fmt.Printf("Read back failed: %v\n", err)
	}
	fmt.Printf("New value: %v\n", value)

	fmt.Printf("PLC communication test completed\n")
}
