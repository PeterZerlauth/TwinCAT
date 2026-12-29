// Command plcclient is a manual ADS client for talking
// to a real PLC: read, write, state, symbols, handles and notifications.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

var (
	routerAddr  = flag.String("router", "", "router to dial, host:port (default 127.0.0.1:48898)")
	targetNetId = flag.String("target", "127.0.0.1.1.1", "target AMS NetId")
	targetPort  = flag.Uint("port", 851, "target AMS port")
	direct      = flag.Bool("direct", false, "skip PortConnect; claim -localams on a real router")
	localams    = flag.String("localams", "", "source AMS NetId to claim in direct mode")
	localport   = flag.Uint("localport", 30000, "source AMS port to claim in direct mode")
)

func main() {
	flag.Parse()
	report, err := os.Create("result.md")
	if err != nil {
		fmt.Printf("Cannot create result.md: %v\n", err)
		return
	}
	defer report.Close()

	failed := false

	fmt.Fprintf(report, "# PLC ADS Client Test Results\n\n")
	fmt.Fprintf(report, "- **Date:** %s\n", time.Now().Format("2006-01-02 15:04:05"))
	routerDesc := "127.0.0.1:48898 (local router)"
	if *routerAddr != "" {
		routerDesc = *routerAddr
		if *direct {
			routerDesc += fmt.Sprintf(" (real router, direct, claimed %s:%d)", *localams, *localport)
		} else {
			routerDesc += " (Go router)"
		}
	}
	fmt.Fprintf(report, "- **Router:** `%s`\n", routerDesc)
	fmt.Fprintf(report, "- **AMS Net ID:** `%s`\n", *targetNetId)
	fmt.Fprintf(report, "- **ADS Port:** `%d`\n", *targetPort)
	fmt.Fprintf(report, "- **Library:** `github.com/PeterZerlauth/TwinCAT`\n\n")
	fmt.Fprintf(report, "> **Note:** This suite writes to `MAIN.byByte`, `MAIN.arrDint`, `MAIN.stTest`,\n")
	fmt.Fprintf(report, "> `MAIN.sText`, `MAIN.sWText`, `MAIN.byWord`, `MAIN.rReal`, `MAIN.bBool`\n")
	fmt.Fprintf(report, "> and calls methods on `MAIN.fbRpc`.\n")
	fmt.Fprintf(report, "> Attribute checks expect `plc/MAIN.TcPOU` imported\n")
	fmt.Fprintf(report, "> into the project and built.\n")
	fmt.Fprintf(report, "> Run it only against a PLC where these writes are safe.\n\n")
	fmt.Fprintf(report, "## Test Results\n\n")

	fmt.Printf("PLC ADS Client Test\n")
	fmt.Printf("===================\n\n")

	var c *client.Client
	if *direct {
		nid, perr := ads.ParseNetId(*localams)
		if perr != nil {
			fmt.Fprintf(report, "[FAIL] -localams %q: %v\n", *localams, perr)
			finish(report, true)
			return
		}
		c, err = client.DialDirect(*routerAddr, nid, uint16(*localport))
		if err != nil {
			testResult(report, "DialDirect router "+*routerAddr, err)
			finish(report, true)
			return
		}
	} else if *routerAddr != "" {
		// -router: dial the given router (e.g. our own
		// adsrouter with a secure route to the PLC).
		var derr error
		c, derr = client.Dial(*routerAddr)
		if derr != nil {
			testResult(report, "Dial router "+*routerAddr, derr)
			finish(report, true)
			return
		}
	} else {
		c = client.NewClient()
	}
	c.Logging(true) // protocol trace on stderr for diagnosis
	defer c.Close()

	// 1. Connect to PLC.
	if err := c.Connect(*targetNetId, uint16(*targetPort)); err != nil {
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
		fmt.Fprintf(report, "| Symbol | Value | Attributes |\n|---|---|---|\n")

		withAttrs := 0
		for _, symbol := range symbols {
			value, readErr := c.Read(symbol.IGroup, symbol.IOffset, symbol.Size)
			if readErr != nil {
				failed = true
				reportf(report, "[FAIL] Read symbol %s: %v\n", symbol.Name, readErr)
				fmt.Fprintf(report, "| `%s` | Read failed | |\n", symbol.Name)
				continue
			}

			// PLC attributes, C# sample style: Name: Value.
			attrStr := ""
			if len(symbol.Attributes) > 0 {
				withAttrs++
				for i, a := range symbol.Attributes {
					if i > 0 {
						attrStr += ", "
					}
					attrStr += fmt.Sprintf("%s: %s", a.Name, a.Value)
				}
			}
			reportf(report, "[PASS] Read symbol %s\n", symbol.Name)
			fmt.Fprintf(report, "| `%s` | `%v` | %s |\n", symbol.Name, value, attrStr)
		}

		reportf(report, "\nTotal symbols: %d (%d with attributes)\n", len(symbols), withAttrs)
	}

	// 4. Verify the symbol attribute upload.
	fmt.Fprintf(report, "\n### Symbol Attributes\n\n")

	if len(symbols) == 0 {
		failed = true
		reportf(report, "[FAIL] Attribute checks skipped: no symbols listed\n")
	} else {
		total, taskAttrs, constAttrs := 0, 0, 0
		for _, symbol := range symbols {
			for _, a := range symbol.Attributes {
				total++
				reportf(report, "- `%s` — %s: %s\n", symbol.Name, a.Name, a.Value)
				switch a.Name {
				case "TcContextName":
					taskAttrs++
				case "const_runtime_replaced":
					constAttrs++
				}
			}
		}
		if total == 0 {
			failed = true
			reportf(report, "[FAIL] No attributes in the upload: re-import "+
				"plc/MAIN.TcPOU, rebuild and re-activate the PLC project\n")
		} else {
			testResult(report, "Symbol upload carries attributes", nil)
			reportf(report, "- Total: %d (TcContextName: %d, const_runtime_replaced: %d)\n",
				total, taskAttrs, constAttrs)
		}

	}

	// 5. Read device information.
	fmt.Fprintf(report, "\n### Device Information\n\n")

	info, err := c.ReadDeviceInfo()
	if !testResult(report, "Read device information", err) {
		failed = true
	} else {
		reportf(report, "- Device: %s\n- Version: %d.%d.%d\n",
			info.Name, info.Version, info.Revision, info.Build)
	}

	// 6. Read symbol information for MAIN.byByte.
	fmt.Fprintf(report, "\n### Symbol Information\n\n")

	sym, err := c.ReadSymbol("MAIN.byByte")
	if !testResult(report, "Read symbol information MAIN.byByte", err) {
		failed = true
	} else {
		reportf(report, "- Name: %s\n- Type: %s\n- Size: %d\n",
			sym.Name, sym.Type, sym.Size)
	}

	// 7. Read and write a typed symbol value.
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

	// 8. Query supported ADS data types.
	fmt.Fprintf(report, "\n### ADS Data Types\n\n")

	dataTypes, err := c.DataTypes()
	if !testResult(report, "Read supported data types", err) {
		failed = true
	} else {
		reportf(report, "- Supported data types: %v\n", dataTypes)
		reportf(report, "- Number of data types: %d\n", len(dataTypes))
	}

	// 9. List the PLC's named data types (0xF00E upload).
	fmt.Fprintf(report, "\n### PLC Data Types\n\n")

	types, err := c.ListDataTypes()
	if !testResult(report, "List PLC data types", err) {
		failed = true
	} else {
		// Recursive dump with wire offsets: the ground
		// truth for struct layout and FB prolog checks.
		for _, dt := range types {
			printDataType(report, dt, 0)
		}
		reportf(report, "\nTotal data types: %d\n", len(types))

		// A user-declared attribute must round-trip. TwinCAT
		// files POU variable attributes on data-type member
		// entries (0xF00E), not on the flat symbol list;
		// plc/MAIN.TcPOU declares OPC.UA.DA on MAIN.stTest.
		foundOn := ""
		for _, symbol := range symbols {
			for _, a := range symbol.Attributes {
				if a.Name == "OPC.UA.DA" && a.Value == "1" {
					foundOn = symbol.Name
				}
			}
		}
		if foundOn == "" {
			foundOn = findDataTypeAttr(types, "OPC.UA.DA", "1")
		}
		if foundOn == "" {
			failed = true
			reportf(report, "[FAIL] No symbol or data type carries OPC.UA.DA:"+
				" re-import plc/MAIN.TcPOU (declares "+
				"{attribute 'OPC.UA.DA' := '1'} on MAIN.stTest), rebuild "+
				"and re-activate\n")
		} else {
			testResult(report, "OPC.UA.DA attribute round-trips", nil)
			reportf(report, "- Found on `%s`\n", foundOn)
		}
	}

	// 10. Read and write an array.
	fmt.Fprintf(report, "\n### Array Read/Write\n\n")

	// MAIN.arrDint is ARRAY[0..3] OF DINT: 16 bytes.
	arrayValues := []any{int32(100), int32(200), int32(300), int32(400)}
	err = c.WriteArray("MAIN.arrDint", ads.DINT, arrayValues)
	if !testResult(report, "WriteArray MAIN.arrDint", err) {
		failed = true
	} else {
		arr, readErr := c.ReadArray("MAIN.arrDint", ads.DINT)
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

	// 11. Create a symbol handle and test handle-based reads/writes.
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
	}

	// 12. Atomic handle resolution: CmdReadWrite on
	// 0xF003 (the C++ AdsLib pattern).
	fmt.Fprintf(report, "\n### Atomic Handle Resolution\n\n")
	reportf(report, "- TC3 serves atomic RW on 0xF003 (name to handle); "+
		"value RW on 0xF005 stays separate.\n")

	rwData, rwErr := c.ReadWrite(ads.IGrpSymHndByName, 0, 4, []byte("MAIN.byWord\x00"))
	if !testResult(report, "ReadWrite 0xF003 for MAIN.byWord handle", rwErr) {
		failed = true
	} else if len(rwData) != 4 {
		failed = true
		reportf(report, "[FAIL] Atomic handle: expected 4 bytes, got %d\n", len(rwData))
	} else {
		rawHandle := binary.LittleEndian.Uint32(rwData)
		reportf(report, "- Handle from atomic RW: %d\n", rawHandle)
		if rawHandle == 0 {
			failed = true
			reportf(report, "[FAIL] Atomic handle is zero\n")
		} else if err := c.DeleteHandle(rawHandle); !testResult(report, "DeleteHandle atomic handle", err) {
			failed = true
		}
	}

	// 13. Read and write directly by symbol name.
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

	// 14. String and WSTRING round-trips.
	fmt.Fprintf(report, "\n### String Read/Write\n\n")

	stringTests := []struct{ name, text string }{
		{"MAIN.sText", "hello PLC"},
		{"MAIN.sWText", "wide text"},
	}
	for _, s := range stringTests {
		if err := c.WriteAny(s.name, s.text); !testResult(report, "WriteAny "+s.name, err) {
			failed = true
			continue
		}
		value, readErr := c.ReadAny(s.name)
		if !testResult(report, "ReadAny "+s.name, readErr) {
			failed = true
			continue
		}
		reportf(report, "- %s read-back: %q\n", s.name, value)
		if value != s.text {
			failed = true
			reportf(report, "[FAIL] Verify %s: expected %q, got %q\n", s.name, s.text, value)
		} else {
			testResult(report, "Verify "+s.name+" value", nil)
		}
	}

	// The generic typed API on the same STRING symbol.
	err = client.WriteValue(c, "MAIN.sText", "generic API")
	if !testResult(report, "WriteValue[string] MAIN.sText", err) {
		failed = true
	} else {
		text, readErr := client.ReadValue[string](c, "MAIN.sText")
		if !testResult(report, "ReadValue[string] after WriteValue", readErr) {
			failed = true
		} else {
			reportf(report, "- ReadValue: %q\n", text)
			if text != "generic API" {
				failed = true
				reportf(report, "[FAIL] Verify ReadValue: expected %q, got %q\n", "generic API", text)
			} else {
				testResult(report, "Verify ReadValue[string] value", nil)
			}
		}
	}

	// 15. Struct read/write (MAIN.stTest).
	fmt.Fprintf(report, "\n### Struct Read/Write\n\n")

	stFields := []ads.StructField{
		ads.Field("Counter", ads.DINT, int32(7)),
		ads.Field("Flag", ads.BOOL, true),
		ads.Field("Scale", ads.REAL, float32(2.5)),
	}
	if err := c.WriteStruct("MAIN.stTest", stFields...); !testResult(report, "WriteStruct MAIN.stTest", err) {
		failed = true
	} else {
		values, readErr := c.ReadStruct("MAIN.stTest", stFields...)
		if !testResult(report, "ReadStruct after WriteStruct", readErr) {
			failed = true
		} else {
			reportf(report, "- Struct values: %v\n", values)
			if !reflect.DeepEqual(values, []any{int32(7), true, float32(2.5)}) {
				failed = true
				reportf(report, "[FAIL] Verify struct: expected [7 true 2.5], got %v\n", values)
			} else {
				testResult(report, "Verify struct values", nil)
			}
		}
	}

	// 16. PLC method calls (TC3 RPC via 0xF005 handles).
	fmt.Fprintf(report, "\n### PLC Method Calls\n\n")

	if err := c.InvokeRpcMethod("MAIN.fbRpc", "NoOp", nil, nil); !testResult(report, "InvokeRpcMethod NoOp", err) {
		failed = true
	} else {
		// nCalls counts invocations; non-zero proves
		// the method ran on the PLC.
		calls, readErr := c.ReadAny("MAIN.fbRpc.nCalls")
		if !testResult(report, "ReadAny MAIN.fbRpc.nCalls", readErr) {
			failed = true
		} else {
			reportf(report, "- nCalls after NoOp: %v\n", calls)
			if n, ok := calls.(int32); !ok || n == 0 {
				failed = true
				reportf(report, "[FAIL] Verify nCalls: expected non-zero DINT, got %v (%T)\n", calls, calls)
			} else {
				testResult(report, "Verify nCalls is non-zero", nil)
			}
		}
	}

	addIn := struct{ A, B int32 }{A: 20, B: 22}
	addOut := struct{ Sum int32 }{}
	if err := c.InvokeRpcMethod("MAIN.fbRpc", "M_Add", &addIn, &addOut); !testResult(report, "InvokeRpcMethod Add(20, 22)", err) {
		failed = true
	} else {
		reportf(report, "- Add(20, 22) = %d\n", addOut.Sum)
		if addOut.Sum != 42 {
			failed = true
			reportf(report, "[FAIL] Verify Add: expected 42, got %d\n", addOut.Sum)
		} else {
			testResult(report, "Verify Add returns 42", nil)
		}
	}

	// 17. PLC-driven struct codec: the 0xF00E registry's
	// wire offsets drive decode/encode — no field spec.
	fmt.Fprintf(report, "\n### PLC-Driven Struct (Auto)\n\n")

	members, err := c.ReadStructAuto("MAIN.stTest")
	if !testResult(report, "ReadStructAuto MAIN.stTest", err) {
		failed = true
	} else {
		reportf(report, "- Decoded members: %v\n", members)
		if autoValue(members, "Counter") != int32(7) ||
			autoValue(members, "Flag") != true ||
			autoValue(members, "Scale") != float32(2.5) {
			failed = true
			reportf(report, "[FAIL] Verify auto struct: expected [7 true 2.5], got %v\n", members)
		} else {
			testResult(report, "Verify auto struct values", nil)
		}
	}

	err = c.WriteStructAuto("MAIN.stTest", []client.StructMember{
		{Name: "Counter", Value: int32(11)},
		{Name: "Flag", Value: false},
		{Name: "Scale", Value: float32(1.25)},
	})
	if !testResult(report, "WriteStructAuto MAIN.stTest", err) {
		failed = true
	} else {
		back, readErr := c.ReadStructAuto("MAIN.stTest")
		if !testResult(report, "ReadStructAuto after WriteStructAuto", readErr) {
			failed = true
		} else {
			reportf(report, "- Read-back members: %v\n", back)
			if autoValue(back, "Counter") != int32(11) ||
				autoValue(back, "Flag") != false ||
				autoValue(back, "Scale") != float32(1.25) {
				failed = true
				reportf(report, "[FAIL] Verify auto write: expected [11 false 1.25], got %v\n", back)
			} else {
				testResult(report, "Verify auto struct write", nil)
			}
		}
	}

	// The FB instance decodes through its 8-byte prologue:
	// nCalls sits at wire offset 8 and must match the
	// flattened member read in the RPC section above.
	fbMembers, err := c.ReadStructAuto("MAIN.fbRpc")
	if !testResult(report, "ReadStructAuto MAIN.fbRpc", err) {
		failed = true
	} else {
		reportf(report, "- FB members: %v\n", fbMembers)
		live, readErr := c.ReadAny("MAIN.fbRpc.nCalls")
		if !testResult(report, "ReadAny MAIN.fbRpc.nCalls for cross-check", readErr) {
			failed = true
		} else if autoValue(fbMembers, "nCalls") != live {
			failed = true
			reportf(report, "[FAIL] Verify FB member: structauto nCalls %v != flattened %v\n",
				autoValue(fbMembers, "nCalls"), live)
		} else {
			testResult(report, "Verify FB member skips the prologue", nil)
		}
	}

	// 18. Write and read the remaining MAIN variables.
	fmt.Fprintf(report, "\n### Remaining Variables\n\n")

	varTests := []struct {
		name  string
		value any
	}{
		{"MAIN.byWord", uint16(1234)},
		{"MAIN.rReal", float32(3.5)},
		{"MAIN.bBool", true},
	}
	for _, v := range varTests {
		if err := c.WriteAny(v.name, v.value); !testResult(report, "WriteAny "+v.name, err) {
			failed = true
			continue
		}
		got, readErr := c.ReadAny(v.name)
		if !testResult(report, "ReadAny "+v.name, readErr) {
			failed = true
			continue
		}
		reportf(report, "- %s read-back: %v\n", v.name, got)
		if got != v.value {
			failed = true
			reportf(report, "[FAIL] Verify %s: expected %v, got %v\n", v.name, v.value, got)
		} else {
			testResult(report, "Verify "+v.name+" value", nil)
		}
	}

	// 19. Delete the symbol handle.
	if handleCreated {
		err = c.DeleteHandle(handle)
		if !testResult(report, "DeleteHandle MAIN.byByte", err) {
			failed = true
		}
	}

	// 20. Register, receive and delete an ADS notification.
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

	// 21. Exercise WriteControl without changing the PLC
	// state: write back the state read from this PLC.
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

func reportf(report *os.File, format string, args ...any) {
	fmt.Printf(format, args...)
	fmt.Fprintf(report, format, args...)
}

// printDataType dumps one data type entry with its wire
// offset, base type and flags; sub-entries recurse, each
// level indented by two spaces.
func printDataType(report *os.File, dt ads.DataTypeEntry, depth int) {
	pad := strings.Repeat("  ", depth)
	reportf(report, "%s- `%s` (%s, %d bytes, offset %d, base 0x%X, flags 0x%X)\n",
		pad, dt.Name, dt.TypeName, dt.Size, dt.Offset, dt.BaseTypeId, dt.Flags)
	for _, d := range dt.ArrayDim {
		reportf(report, "%s  - array [%d..%d], %d elements\n",
			pad, d.LowerBound, d.LowerBound+d.Elements-1, d.Elements)
	}
	for _, sub := range dt.SubEntries {
		printDataType(report, sub, depth+1)
	}
	for _, a := range dt.Attributes {
		reportf(report, "%s  - attribute `%s: %s`\n", pad, a.Name, a.Value)
	}
	for _, ev := range dt.EnumValues {
		reportf(report, "%s  - enum value `%s` = %v\n", pad, ev.Name, ev.Value)
	}
}

// findDataTypeAttr searches the data-type tree (recursively)
// for an attribute with the given name and value. Returns the
// owning entry's name, or "" when nothing carries it. TwinCAT
// files POU variable attributes on data-type members, not on
// the flat symbol list, so the symbol upload alone misses them.
func findDataTypeAttr(types []ads.DataTypeEntry, name, value string) string {
	for _, dt := range types {
		for _, a := range dt.Attributes {
			if a.Name == name && a.Value == value {
				return dt.Name
			}
		}
		if found := findDataTypeAttr(dt.SubEntries, name, value); found != "" {
			return found
		}
	}
	return ""
}

// autoValue returns a decoded struct member's value
// by name, nil when the member is absent.
func autoValue(members []client.StructMember, name string) any {
	for _, m := range members {
		if m.Name == name {
			return m.Value
		}
	}
	return nil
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
