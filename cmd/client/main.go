package main

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/internal/client"
)

func main() {
	c := client.NewClient()
	defer func() { _ = c.Close() }()

	// Connect to the example server on localhost.
	if err := c.Connect("127.0.0.1.1.1", 26000); err != nil {
		panic(err)
	}

	value, err := c.ReadAny("MAIN.byByte")
	if err != nil {
		panic(err)
	}
	fmt.Println("Read:", value)

	if err := c.WriteAny("MAIN.byByte", uint8(42)); err != nil {
		panic(err)
	}
	fmt.Println("Wrote 42 to MAIN.byByte")
}
