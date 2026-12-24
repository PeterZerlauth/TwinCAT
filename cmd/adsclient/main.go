package main

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

func main() {
	c := client.NewClient()
	defer c.Close()

	// Connect to the example server (cmd/adsserver) on this machine: the
	// localhost AMS NetId plus the server's default AMS port (26000), so the
	// reads and writes below address real variables.
	if err := c.Connect(ads.NetIdLocalhost.String(), 26000); err != nil {
		panic(err)
	}

	// Read symbol
	value, err := c.Read("MAIN.byByte")
	if err != nil {
		panic(err)
	}
	fmt.Println("Read:", value)

	// Write symbol
	if err := c.Write("MAIN.byByte", uint8(42)); err != nil {
		panic(err)
	}

	// Read symbol information
	info, err := c.SymbolInfo("MAIN.byByte")
	if err != nil {
		panic(err)
	}
	fmt.Println("Symbol:", info)

	// List symbols
	symbols, err := c.ListSymbols()
	if err != nil {
		panic(err)
	}
	fmt.Println("Symbols:", symbols)

	// List data types
	dataTypes, err := c.DataTypes()
	if err != nil {
		panic(err)
	}
	fmt.Println("Data types:", dataTypes)

	// Read device state
	state, err := c.GetState()
	if err != nil {
		panic(err)
	}
	fmt.Println("State:", state)

	// Read device information
	device, err := c.ReadDeviceInfo()
	if err != nil {
		panic(err)
	}
	fmt.Println("Device:", device)

	// Set device state
	if err := c.SetState(state); err != nil {
		panic(err)
	}

	// Read/write by handle
	handle, err := c.GetHandle("MAIN.byByte")
	if err != nil {
		panic(err)
	}

	handleValue, err := c.ReadByHandle(handle, 1)
	if err != nil {
		panic(err)
	}
	fmt.Println("Handle read:", handleValue)

	if err := c.WriteByHandle(handle, []byte{42}); err != nil {
		panic(err)
	}

	if err := c.ReleaseHandle(handle); err != nil {
		panic(err)
	}

	// Invoke an RPC method hosted by the server (see RegisterRpcMethod in
	// cmd/adsserver): MAIN.calc.Sum adds two DINT values.
	ret, outs, err := c.InvokeRpcMethod("MAIN.calc", "Sum", int32(3), int32(4))
	if err != nil {
		panic(err)
	}
	fmt.Println("RPC MAIN.calc.Sum(3,4):", ret, "out:", outs)
}
