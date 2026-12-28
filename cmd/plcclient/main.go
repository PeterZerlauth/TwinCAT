// Command plcclient is a manual ADS client for talking
// to a real PLC: read, write, state, notifications.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

func main() {
	netID := flag.String("netid", "127.0.0.1.1.1", "AMS NetID")
	port := flag.Int("port", 851, "AMS port")
	output := flag.String("output", "", "output file (default: stdout)")
	flag.Parse()

	// Setup logger (stdout + optional file)
	w := io.Writer(os.Stdout)
	if *output != "" {
		f, err := os.Create(*output)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to create output file: %v\n", err)
			os.Exit(1)
		}
		defer f.Close()
		// Write to both stdout and file
		w = io.MultiWriter(os.Stdout, f)
	}

	c := client.NewClient()
	defer c.Close()

	// Connect to PLC
	if err := c.Connect(*netID, uint16(*port)); err != nil {
		fmt.Fprintf(w, "Connect failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintf(w, "Connected to PLC\n")

	// Run all tests
	runTests(c, w)
}

// runTests executes all PLC tests and writes results to w.
func runTests(c *client.Client, w io.Writer) {
	// 1. Read ADS and device state
	st, err := c.ReadState()
	if err != nil {
		fmt.Fprintf(w, "Read state failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "ADS State: %d, Device State: %d\n",
			st.AdsState, st.DevState)
	}

	// 2. List all PLC symbols
	symbols, err := c.ListSymbols()
	if err != nil {
		fmt.Fprintf(w, "List symbols failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "PLC Symbols:\n")
		for _, symbol := range symbols {
			value, err := c.Read(symbol.IGroup, symbol.IOffset, symbol.Size)
			if err != nil {
				fmt.Fprintf(w, "- %s: read failed: %v\n", symbol.Name, err)
				continue
			}
			fmt.Fprintf(w, "- %s = %v\n", symbol.Name, value)
		}
		fmt.Fprintf(w, "Total symbols: %d\n", len(symbols))
	}

	// 3. Read array
	arr, err := c.ReadArray("MAIN.arrDint", ads.DTDInt)
	if err != nil {
		fmt.Fprintf(w, "Read array failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Array arrDint:\n")
		for i, value := range arr {
			fmt.Fprintf(w, "[%d] = %v\n", i, value)
		}
	}

	// 4. Write array
	newArr := []any{int32(100), int32(200), int32(300)}
	if err := c.WriteArray("MAIN.arrDint", ads.DTDInt, newArr); err != nil {
		fmt.Fprintf(w, "Write array failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Array arrDint written: [100, 200, 300]\n")
	}

	// 5. Read device information
	info, err := c.ReadDeviceInfo()
	if err != nil {
		fmt.Fprintf(w, "Read device info failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Device: %s, Version: %d.%d.%d\n",
			info.Name, info.Version, info.Revision, info.Build)
	}

	// 6. Read symbol information
	sym, err := c.ReadSymbol("MAIN.byByte")
	if err != nil {
		fmt.Fprintf(w, "Read symbol failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Symbol: %s, Type: %s, Size: %d\n",
			sym.Name, sym.Type, sym.Size)
	}

	// 7. Create handle and read by handle
	handle, err := c.CreateHandle("MAIN.byByte")
	if err != nil {
		fmt.Fprintf(w, "Create handle failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Handle created: %d\n", handle)
		data, err := c.ReadByHandle(handle, sym.Size)
		if err != nil {
			fmt.Fprintf(w, "Read by handle failed: %v\n", err)
		} else {
			fmt.Fprintf(w, "Read by handle: %v\n", data)
		}
	}

	// 8. Read by name
	data, err := c.ReadByName("MAIN.byByte", sym.Size)
	if err != nil {
		fmt.Fprintf(w, "Read by name failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Read by name: %v\n", data)
	}

	// 9. Read symbol value
	value, err := c.ReadAny("MAIN.byByte")
	if err != nil {
		fmt.Fprintf(w, "Read value failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Current value: %v\n", value)
	}

	// 10. Write symbol value
	if err := c.WriteAny("MAIN.byByte", uint8(42)); err != nil {
		fmt.Fprintf(w, "Write value failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Value written: 42\n")
	}

	// 11. Write by name
	if err := c.WriteByName("MAIN.byByte", []byte{99}); err != nil {
		fmt.Fprintf(w, "Write by name failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Write by name: 99\n")
	}

	// 12. Read value again
	value, err = c.ReadAny("MAIN.byByte")
	if err != nil {
		fmt.Fprintf(w, "Read back failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "New value: %v\n", value)
	}

	// 13. ReadWrite (atomic read+write)
	readData, err := c.ReadWrite(ads.IGrpSymValByHnd, handle, sym.Size, []byte{77})
	if err != nil {
		fmt.Fprintf(w, "ReadWrite failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "ReadWrite read back: %v\n", readData)
	}

	// 14. Add notification
	notifyHandle, samples, err := c.AddNotification("MAIN.byByte", ads.TransServerCycle, 100000000) // 100ms
	if err != nil {
		fmt.Fprintf(w, "Add notification failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Notification added, handle: %d\n", notifyHandle)
		// Try to read one sample (non-blocking with timeout)
		select {
		case sample := <-samples:
			fmt.Fprintf(w, "Notification sample: %v\n", sample)
		default:
			fmt.Fprintf(w, "No notification sample available yet\n")
		}
		// Delete notification
		if err := c.DeleteNotification(notifyHandle); err != nil {
			fmt.Fprintf(w, "Delete notification failed: %v\n", err)
		} else {
			fmt.Fprintf(w, "Notification deleted\n")
		}
	}

	// 15. Write control (set state)
	if err := c.WriteControl(ads.StateRun, 0, nil); err != nil {
		fmt.Fprintf(w, "Write control failed: %v\n", err)
	} else {
		fmt.Fprintf(w, "Write control: state set to RUN\n")
	}

	fmt.Fprintf(w, "PLC communication test completed\n")
}
