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
	fmt.Println("Wrote 42 to MAIN.byByte")
}
