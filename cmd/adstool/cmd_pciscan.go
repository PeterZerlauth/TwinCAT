// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_pciscan.go — port of RouterAccess::PciScan (RouterAccess.cpp):
// the PCI bus search request and the slot response printing.

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// pciSlotBytes is sizeof(SearchPciSlotResNew): six base addresses
// plus sizes, bus, slot, IRQ and port register.
const pciSlotBytes = 60

// pciMaxSlots is SearchPciBusResNew::MAXSLOTRESPONSE.
const pciMaxSlots = 64

// pciScan ports RouterAccess::PciScan: group 5 offset 3 carries an
// 8-byte vendor/device quad request and the slot response.
func pciScan(device *client.Client, pciId uint64) {
	var req [8]byte
	binary.LittleEndian.PutUint16(req[0:], uint16(pciId>>48)) // vendor
	binary.LittleEndian.PutUint16(req[2:], uint16(pciId>>32)) // device
	binary.LittleEndian.PutUint16(req[4:], uint16(pciId>>16)) // subVendor
	binary.LittleEndian.PutUint16(req[6:], uint16(pciId))     // subSystem

	data, err := device.ReadWrite(5, 3, 4+pciMaxSlots*pciSlotBytes, req[:])
	if err != nil {
		logError("PciScan(): failed with: 0x" +
			hex(uint64(requestErr(err))) + "\n")
		return
	}
	if len(data) < 4 {
		logError("PciScan(): response too short to hold a slot count: " +
			dec(uint64(len(data))) + "\n")
		return
	}
	nFound := uint64(binary.LittleEndian.Uint32(data[0:4]))
	if nFound > pciMaxSlots {
		logWarn("PciScan(): data seems corrupt. Slot count 0x" +
			hex(nFound) + " exceeds maximum 0x" +
			hex(pciMaxSlots) + " -> truncating\n")
	}
	limit := nFound
	if pciMaxSlots < limit {
		limit = pciMaxSlots
	}
	if received := uint64(len(data)-4) / pciSlotBytes; received < limit {
		limit = received
	}
	fmt.Println("PCI devices found: " + dec(limit))
	for i := uint64(0); i < limit; i++ {
		off := 4 + i*pciSlotBytes
		high := uint64(binary.LittleEndian.Uint32(data[off+4:]))
		low := uint64(binary.LittleEndian.Uint32(data[off:]))
		bus := binary.LittleEndian.Uint32(data[off+48:])
		slot := binary.LittleEndian.Uint32(data[off+52:])
		fmt.Printf("%d:%d @ 0x%016x\n", bus, slot, high<<32|low)
	}
}

// runPCIScan ports RunPCIScan: the RouterAccess device defaults to
// port 1; a 32-bit pci_id shifts into the vendor/device slot.
func runPCIScan(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	device := newClient(gw, netId, portOr(port, 1))
	defer device.Close()
	pciId := args.popUint("pciscan pci_id is missing", 64)
	if pciId <= math.MaxUint32 {
		pciId <<= 32
	}
	pciScan(device, pciId)
	return 0
}
