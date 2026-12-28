// Command plcclient is a manual ADS client for talking
// to a real PLC: read, write, state, symbols, handles and notifications.
package main

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

func reportf(report *os.File, format string, args ...any) {
	fmt.Printf(format, args...)
	fmt.Fprintf(report, format, args...)
}

func testResult(report *os.File, name string, err error) bool {
	if err != nil {
		reportf(report, "[FAIL] %s: %v\n", name, err)
		return false
	}

	reportf(report, "[PASS] %s\n", name)
	return true
}

func finish(report *os.File, failed bool) {
	fmt.Fprintf(report, "\n## Overall Result\n\n")

	if failed {
		reportf(report, "Overall status: FAIL\n")
	} else {
		reportf(report, "Overall status: PASS\n")
	}

	reportf(report, "\nTest completed at: %s\n",
		time.Now().Format("2006-01-02 15:04:05"))
	fmt.Printf("\nResult report written to result.md\n")
}

func main() {
	report, err := os.Create("result.md")
	if err != nil {
		fmt.Printf("Cannot create result.md: %v\n", err)
		return
	}
	defer report.Close()

	failed := false

	fmt.Fprintf(report, "# PLC ADS Client Test Results\n\n")
	fmt.Fprintf(report, "- **Date:** %s\n", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Fprintf(report, "- **AMS Net ID:** `127.0.0.1.1.1`\n")
	fmt.Fprintf(report, "- **ADS Port:** `851`\n")
	fmt.Fprintf(report, "- **Library:** `github.com/PeterZerlauth/TwinCAT`\n\n")
	fmt.Fprintf(report, "> **Note:** This test suite writes to `MAIN.byByte` and `MAIN.arrDint`.\n")
	fmt.Fprintf(report, "> Run it only against a PLC where these writes are safe.\n\n")
	fmt.Fprintf(report, "## Test Results\n\n")

	fmt.Printf("PLC ADS Client Test\n")
	fmt.Printf("===================\n\n")

	c := client.NewClient()
	c.Logging(true) // protocol trace on stderr for diagnosis
	defer c.Close()

	// 1. Connect to PLC.
	if err := c.Connect("127.0.0.1.1.1", 851); err != nil {
		testResult(report, "Connect to PLC", err)
		finish(report, true)
		return
	}
	testResult(report, "Connect to PLC", nil)

	// 2. Read ADS and device state.
	fmt.Fprintf(report, "\n### ADS and Device State\n\n")

	state, err := c.ReadState()
	stateOK := false
	if !testResult(report, "Read ADS/device state", err) {
		failed = true
	} else {
		stateOK = true
		reportf(report, "- ADS State: %d\n- Device State: %d\n",
			state.AdsState, state.DevState)
	}

	// 3. List symbols and read each symbol.
	fmt.Fprintf(report, "\n### PLC Symbols\n\n")

	symbols, err := c.ListSymbols()
	if !testResult(report, "List PLC symbols", err) {
		failed = true
	} else {
		fmt.Fprintf(report, "| Symbol | Value |\n|---|---|\n")

		for _, symbol := range symbols {
			value, readErr := c.Read(symbol.IGroup, symbol.IOffset, symbol.Size)
			if readErr != nil {
				failed = true
				reportf(report, "[FAIL] Read symbol %s: %v\n", symbol.Name, readErr)
				fmt.Fprintf(report, "| `%s` | Read failed |\n", symbol.Name)
				continue
			}

			reportf(report, "[PASS] Read symbol %s\n", symbol.Name)
			fmt.Fprintf(report, "| `%s` | `%v` |\n", symbol.Name, value)
		}

		reportf(report, "\nTotal symbols: %d\n", len(symbols))
	}

	// 4. Read device information.
	fmt.Fprintf(report, "\n### Device Information\n\n")

	info, err := c.ReadDeviceInfo()
	if !testResult(report, "Read device information", err) {
		failed = true
	} else {
		reportf(report, "- Device: %s\n- Version: %d.%d.%d\n",
			info.Name, info.Version, info.Revision, info.Build)
	}

	// 5. Read symbol information for MAIN.byByte.
	fmt.Fprintf(report, "\n### Symbol Information\n\n")

	sym, err := c.ReadSymbol("MAIN.byByte")
	if !testResult(report, "Read symbol information MAIN.byByte", err) {
		failed = true
	} else {
		reportf(report, "- Name: %s\n- Type: %s\n- Size: %d\n",
			sym.Name, sym.Type, sym.Size)
	}

	// 6. Read and write a typed symbol value.
	fmt.Fprintf(report, "\n### Typed Symbol Read/Write\n\n")

	value, err := c.ReadAny("MAIN.byByte")
	if !testResult(report, "ReadAny MAIN.byByte", err) {
		failed = true
	} else {
		reportf(report, "- Initial value: %v\n", value)
	}

	err = c.WriteAny("MAIN.byByte", uint8(42))
	if !testResult(report, "WriteAny 42 to MAIN.byByte", err) {
		failed = true
	} else {
		value, err = c.ReadAny("MAIN.byByte")
		if !testResult(report, "ReadAny after WriteAny", err) {
			failed = true
		} else {
			reportf(report, "- Read-back value: %v\n", value)
			if value != uint8(42) {
				failed = true
				reportf(report, "[FAIL] Verify typed write: expected 42, got %v\n", value)
			} else {
				testResult(report, "Verify typed write value is 42", nil)
			}
		}
	}

	// 7. Query supported ADS data types.
	fmt.Fprintf(report, "\n### ADS Data Types\n\n")

	dataTypes, err := c.DataTypes()
	if !testResult(report, "Read supported data types", err) {
		failed = true
	} else {
		reportf(report, "- Supported data types: %v\n", dataTypes)
		reportf(report, "- Number of data types: %d\n", len(dataTypes))
	}

	// 8. Read and write an array.
	fmt.Fprintf(report, "\n### Array Read/Write\n\n")

	// MAIN.arrDint is ARRAY[0..3] OF DINT: 16 bytes.
	arrayValues := []any{int32(100), int32(200), int32(300), int32(400)}
	err = c.WriteArray("MAIN.arrDint", ads.DTDInt, arrayValues)
	if !testResult(report, "WriteArray MAIN.arrDint", err) {
		failed = true
	} else {
		arr, readErr := c.ReadArray("MAIN.arrDint", ads.DTDInt)
		if !testResult(report, "ReadArray after WriteArray", readErr) {
			failed = true
		} else {
			reportf(report, "- Array values: %v\n", arr)
			if !reflect.DeepEqual(arr, arrayValues) {
				failed = true
				reportf(report, "[FAIL] Verify array: expected %v, got %v\n",
					arrayValues, arr)
			} else {
				testResult(report, "Verify array values", nil)
			}
		}
	}

	// 9. Create a symbol handle and test handle-based reads/writes.
	fmt.Fprintf(report, "\n### Handle-Based Read/Write\n\n")

	handle, err := c.CreateHandle("MAIN.byByte")
	handleCreated := err == nil
	if !testResult(report, "CreateHandle MAIN.byByte", err) {
		failed = true
	}

	if handleCreated {
		reportf(report, "- Handle: %d\n", handle)
	}

	if handleCreated && sym.Size == 0 {
		failed = true
		reportf(report, "[FAIL] Handle-based ops skipped: symbol size unknown\n")
	}

	if handleCreated && sym.Size > 0 {
		rawValue, readErr := c.ReadByHandle(handle, sym.Size)
		if !testResult(report, "ReadByHandle MAIN.byByte", readErr) {
			failed = true
		} else {
			reportf(report, "- Raw value: %v\n", rawValue)
		}

		writeErr := c.WriteByHandle(handle, []byte{43})
		if !testResult(report, "WriteByHandle 43", writeErr) {
			failed = true
		} else {
			readBack, readErr := c.ReadByHandle(handle, sym.Size)
			if !testResult(report, "ReadByHandle after WriteByHandle", readErr) {
				failed = true
			} else {
				reportf(report, "- Read-back bytes: %v\n", readBack)
				if !bytes.Equal(readBack, []byte{43}) {
					failed = true
					reportf(report, "[FAIL] Verify handle write: expected [43], got %v\n", readBack)
				} else {
					testResult(report, "Verify handle write value is 43", nil)
				}
			}
		}

		// 10. Atomic read/write using a symbol handle.
		rwData, rwErr := c.ReadWriteByHandle(handle, sym.Size, []byte{46})
		if !testResult(report, "ReadWriteByHandle MAIN.byByte", rwErr) {
			failed = true
		} else {
			reportf(report, "- Read data returned by ReadWriteByHandle: %v\n", rwData)
		}
	}

	// 11. Read and write directly by symbol name.
	fmt.Fprintf(report, "\n### Name-Based Raw Read/Write\n\n")

	if sym.Size == 0 {
		failed = true
		reportf(report, "[FAIL] Name-based ops skipped: symbol size unknown\n")
	} else {
		rawValue, readErr := c.ReadByName("MAIN.byByte", sym.Size)
		if !testResult(report, "ReadByName MAIN.byByte", readErr) {
			failed = true
		} else {
			reportf(report, "- Raw value: %v\n", rawValue)
		}

		writeErr := c.WriteByName("MAIN.byByte", []byte{44})
		if !testResult(report, "WriteByName 44", writeErr) {
			failed = true
		} else {
			readBack, readErr := c.ReadByName("MAIN.byByte", sym.Size)
			if !testResult(report, "ReadByName after WriteByName", readErr) {
				failed = true
			} else {
				reportf(report, "- Read-back bytes: %v\n", readBack)
				if !bytes.Equal(readBack, []byte{44}) {
					failed = true
					reportf(report, "[FAIL] Verify name write: expected [44], got %v\n", readBack)
				} else {
					testResult(report, "Verify name write value is 44", nil)
				}
			}
		}
	}

	// 12. Atomic raw read/write through the generic API.
	// TC3 only serves RW on handles (0x4040 -> 0x0701).
	fmt.Fprintf(report, "\n### Raw ReadWrite\n\n")

	if sym.Size == 0 {
		failed = true
		reportf(report, "[FAIL] Raw ReadWrite skipped: symbol size unknown\n")
	} else if !handleCreated {
		failed = true
		reportf(report, "[FAIL] Raw ReadWrite skipped: symbol handle unavailable\n")
	} else {
		rwData, rwErr := c.ReadWrite(ads.IGrpSymValByHnd, handle, sym.Size, []byte{45})
		if !testResult(report, "ReadWrite MAIN.byByte", rwErr) {
			failed = true
		} else {
			reportf(report, "- Read data returned by ReadWrite: %v\n", rwData)
		}
	}

	// 13. Delete the symbol handle.
	if handleCreated {
		err = c.DeleteHandle(handle)
		if !testResult(report, "DeleteHandle MAIN.byByte", err) {
			failed = true
		}
	}

	// 14. Register, receive and delete an ADS notification.
	fmt.Fprintf(report, "\n### ADS Notifications\n\n")

	notificationHandle, samples, err := c.AddNotification(
		"MAIN.byByte",
		ads.TransServerCycle,
		100*time.Millisecond,
	)
	if !testResult(report, "AddNotification MAIN.byByte", err) {
		failed = true
	} else {
		reportf(report, "- Notification handle: %d\n", notificationHandle)

		select {
		case sample, ok := <-samples:
			if !ok {
				failed = true
				reportf(report, "[FAIL] Notification channel closed before receiving a sample\n")
			} else {
				testResult(report, "Receive ADS notification sample", nil)
				reportf(report, "- Timestamp: %v\n- Handle: %d\n- Value: %v\n",
					sample.Timestamp, sample.Handle, sample.Value)
			}
		case <-time.After(1500 * time.Millisecond):
			failed = true
			reportf(report, "[FAIL] Receive ADS notification sample: timeout\n")
		}

		if err := c.DeleteNotification(notificationHandle); !testResult(report, "DeleteNotification", err) {
			failed = true
		}
	}

	// 15. Exercise WriteControl without changing the PLC state:
	// write back the state pair read from this same PLC.
	fmt.Fprintf(report, "\n### ADS Control\n\n")

	if stateOK {
		err = c.WriteControl(state.AdsState, state.DevState, nil)
		if !testResult(report, "WriteControl using current state", err) {
			failed = true
		}
	} else {
		failed = true
		reportf(report, "[FAIL] WriteControl skipped: initial state could not be read\n")
	}

	finish(report, failed)
}
