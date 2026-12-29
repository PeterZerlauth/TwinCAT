// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_plc.go — port of SymbolAccess (SymbolAccess.cpp): the symbol
// upload parse, typed read/write and the JSON symbol listing.

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// symbolEntryHeader ports AdsSymbolEntry: 30 packed little-endian bytes.
type symbolEntryHeader struct {
	entryLength   uint32
	iGroup        uint32
	iOffs         uint32
	size          uint32
	dataType      uint32
	flags         uint32
	nameLength    uint16
	typeLength    uint16
	commentLength uint16
}

// symbolEntry ports SymbolEntry: the header plus its strings.
type symbolEntry struct {
	header   symbolEntryHeader
	name     string
	typeName string
	comment  string
}

// parseSymbolEntry ports SymbolEntry::Parse. lengthLimit must equal
// len(data): the caller walks the blob with both in lockstep.
func parseSymbolEntry(data []byte, lengthLimit uint32) symbolEntry {
	if 30 > lengthLimit {
		logError("Parse(): Read data to short to contain symbol info: " +
			dec(uint64(lengthLimit)) + "\n")
		panic(adsErr{1798})
	}
	var h symbolEntryHeader
	h.entryLength = binary.LittleEndian.Uint32(data[0:4])
	h.iGroup = binary.LittleEndian.Uint32(data[4:8])
	h.iOffs = binary.LittleEndian.Uint32(data[8:12])
	h.size = binary.LittleEndian.Uint32(data[12:16])
	h.dataType = binary.LittleEndian.Uint32(data[16:20])
	h.flags = binary.LittleEndian.Uint32(data[20:24])
	h.nameLength = binary.LittleEndian.Uint16(data[24:26])
	h.typeLength = binary.LittleEndian.Uint16(data[26:28])
	h.commentLength = binary.LittleEndian.Uint16(data[28:30])
	if h.entryLength < 30 || h.entryLength > lengthLimit {
		logError("Parse(): Corrupt entry length: " +
			dec(uint64(h.entryLength)) + "\n")
		panic(adsErr{1798})
	}
	lengthLimit = h.entryLength - 30
	data = data[30:]

	if uint32(h.nameLength) >= lengthLimit {
		logError("Parse(): Corrupt nameLength: " +
			dec(uint64(h.nameLength)) + "\n")
		panic(adsErr{1798})
	}
	name := string(data[:h.nameLength])
	lengthLimit -= uint32(h.nameLength) + 1
	data = data[h.nameLength+1:]

	if uint32(h.typeLength) >= lengthLimit {
		logError("Parse(): Corrupt typeLength: " +
			dec(uint64(h.typeLength)) + "\n")
		panic(adsErr{1798})
	}
	typeName := string(data[:h.typeLength])
	lengthLimit -= uint32(h.typeLength) + 1
	data = data[h.typeLength+1:]

	if uint32(h.commentLength) >= lengthLimit {
		logError("Parse(): Corrupt commentLength: " +
			dec(uint64(h.commentLength)) + "\n")
		panic(adsErr{1798})
	}
	comment := string(data[:h.commentLength])
	return symbolEntry{header: h, name: name, typeName: typeName,
		comment: comment}
}

// fetchSymbolEntries ports FetchSymbolEntries: the upload info
// (0xF00C) then the blob (0xF00B); duplicate names keep the first.
func fetchSymbolEntries(device *client.Client) map[string]symbolEntry {
	info, err := device.Read(ads.IGrpSymUploadInfo, 0, 8)
	if err != nil {
		status := requestErr(err)
		logError("FetchSymbolEntries(): Reading symbol info failed with: 0x" +
			hex(uint64(status)) + "\n")
		panic(adsErr{status})
	}
	if len(info) != 8 {
		logError("FetchSymbolEntries(): Corrupt symbol upload info length: " +
			dec(uint64(len(info))) + "\n")
		panic(adsErr{1798})
	}
	// nSymSize is letoh'd in place; nSymbols stays raw for the log
	nSymbols := binary.LittleEndian.Uint32(info[0:4])
	nSymSize := binary.LittleEndian.Uint32(info[4:8])

	blob, err := device.Read(ads.IGrpSymUpload, 0, nSymSize)
	if err != nil {
		status := requestErr(err)
		logError("FetchSymbolEntries(): Reading symbols failed with: 0x" +
			hex(uint64(status)) + "\n")
		panic(adsErr{status})
	}

	entries := make(map[string]symbolEntry)
	data := blob
	remaining := uint32(len(blob))
	for nSymbols != 0 { // mirrors "while (nSymbols--)"
		nSymbols--
		next := parseSymbolEntry(data, remaining)
		// walk by the parsed entryLength, not a dup's announced one
		length := next.header.entryLength
		if _, dup := entries[next.name]; !dup {
			entries[next.name] = next
		}
		remaining -= length
		data = data[length:]
		if remaining == 0 {
			return entries
		}
	}
	logError("FetchSymbolEntries(): nSymbols: " + dec(uint64(nSymbolsRaw(info))) +
		" nSymSize:" + dec(uint64(nSymSize)) + "'\n")
	panic(adsErr{1798})
}

// nSymbolsRaw re-reads the raw (un-decremented) symbol count.
func nSymbolsRaw(info []byte) uint32 {
	return binary.LittleEndian.Uint32(info[0:4])
}

// dec formats an unsigned value like std::dec.
func dec(v uint64) string { return strconv.FormatUint(v, 10) }

// hex formats an unsigned value like std::hex (lowercase, no padding).
func hex(v uint64) string { return strconv.FormatUint(v, 16) }

// readSymbol ports SymbolAccess::Read: fetch the table, read the value
// and print it per the declared dataType.
func readSymbol(device *client.Client, name string) int64 {
	entries := fetchSymbolEntries(device)
	entry, ok := entries[name]
	if !ok {
		logWarn("Read(): symbol '" + name + "' not found\n")
		return 1808 // ADSERR_DEVICE_SYMBOLNOTFOUND
	}
	data, err := device.Read(entry.header.iGroup, entry.header.iOffs,
		entry.header.size)
	if err != nil {
		status := requestErr(err)
		failWithHex("Read", status)
		return status
	}
	return plcPrint(entry, name, data)
}

// plcPrint ports the Read print lambda: short reads fail under the
// operator()() log prefix; success prints dec + letoh(value).
func plcPrint(entry symbolEntry, name string, data []byte) int64 {
	short := func(typeSize uint32) bool {
		if uint32(len(data)) < typeSize {
			logError("operator()(): symbol '" + name + "' read " +
				dec(uint64(len(data))) + " bytes for a " +
				dec(uint64(typeSize)) + " byte type\n")
			return true
		}
		return false
	}
	switch entry.header.dataType {
	case 0x2: // INT
		if short(2) {
			return 1798
		}
		fmt.Println(int64(int16(binary.LittleEndian.Uint16(data))))
	case 0x3: // DINT
		if short(4) {
			return 1798
		}
		fmt.Println(int64(int32(binary.LittleEndian.Uint32(data))))
	case 0x4: // REAL
		if short(4) {
			return 1798
		}
		fmt.Println(plcFormatFloat(float64(math.Float32frombits(
			binary.LittleEndian.Uint32(data))), 32))
	case 0x5: // LREAL
		if short(8) {
			return 1798
		}
		fmt.Println(plcFormatFloat(math.Float64frombits(
			binary.LittleEndian.Uint64(data)), 64))
	case 0x11, 0x21: // BYTE, BOOL
		if short(1) {
			return 1798
		}
		fmt.Println(uint64(data[0]))
	case 0x12: // WORD, UINT
		if short(2) {
			return 1798
		}
		fmt.Println(uint64(binary.LittleEndian.Uint16(data)))
	case 0x13: // DWORD, UDINT
		if short(4) {
			return 1798
		}
		fmt.Println(uint64(binary.LittleEndian.Uint32(data)))
	case 0x15: // LWORD, ULINT
		if short(8) {
			return 1798
		}
		fmt.Println(binary.LittleEndian.Uint64(data))
	default:
		logWarn("Read(): Unknown type '" + entry.typeName +
			"' output in binary\n")
		os.Stdout.Write(data)
	}
	return 0 // !std::cout.good() is always false in Go
}

// plcFormatFloat ports "os << std::dec << value" for floats:
// defaultfloat with precision 6; inf/nan keep their C++ spellings
// (a sign bit makes NaN print as "-nan").
func plcFormatFloat(v float64, bits int) string {
	switch {
	case math.IsNaN(v):
		if math.Signbit(v) {
			return "-nan"
		}
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	return strconv.FormatFloat(v, 'g', 6, bits)
}

// writeSymbol ports SymbolAccess::Write: fetch the table and dispatch
// on the declared dataType; unknown types are written as string.
func writeSymbol(device *client.Client, name, value string) int64 {
	entries := fetchSymbolEntries(device)
	entry, ok := entries[name]
	if !ok {
		logWarn("Write(): symbol '" + name + "' not found\n")
		return 1808
	}
	switch entry.header.dataType {
	case 0x2: // INT
		return plcWriteInt(device, entry, value, 16, true, false)
	case 0x3: // DINT
		return plcWriteInt(device, entry, value, 32, true, false)
	case 0x4: // REAL
		return plcWriteFloat(device, entry, value, 32)
	case 0x5: // LREAL
		return plcWriteFloat(device, entry, value, 64)
	case 0x11, 0x21: // BYTE, BOOL
		return plcWriteInt(device, entry, value, 16, false, true)
	case 0x12: // WORD, UINT
		return plcWriteInt(device, entry, value, 16, false, false)
	case 0x13: // DWORD, UDINT
		return plcWriteInt(device, entry, value, 32, false, false)
	case 0x15: // LWORD, ULINT
		return plcWriteInt(device, entry, value, 64, false, false)
	default:
		logWarn("Write(): Unknown type '" + entry.typeName +
			"' writting as string\n") // sic
		return plcWriteString(device, entry, value)
	}
}

// plcWriteInt ports the Write<T> integer templates and the uint8_t
// specialization (which parses into a uint16 first, then range-checks).
func plcWriteInt(device *client.Client, entry symbolEntry, v string,
	bits int, signed, u8spec bool) int64 {
	if v == "" {
		if u8spec {
			logError("Write<unsigned char><uint8_t>() empty strings " +
				"are not supported\n")
		} else {
			logError("Write<T>() empty strings are not supported\n")
		}
		return 1798
	}
	parseInt := bits
	if u8spec {
		parseInt = 16
	}
	// only a lowercase "0x" prefix selects hex mode (v.rfind("0x", 0))
	val, fail := numGetNum(v, strings.HasPrefix(v, "0x"), parseInt, signed)
	if fail {
		if u8spec {
			logError("Write<unsigned char>() parsing '" + v + "' failed\n")
		} else {
			logError("Write() parsing '" + v + "' failed\n")
		}
		return 1798
	}
	var b [8]byte
	if u8spec {
		if val > 255 {
			logError("Write<unsigned char>() '" + v +
				"' does not fit into a single byte\n")
			return 1798
		}
		b[0] = byte(val)
		return plcWriteRaw(device, entry, b[:1])
	}
	switch bits {
	case 16:
		binary.LittleEndian.PutUint16(b[:], uint16(val))
		return plcWriteRaw(device, entry, b[:2])
	case 32:
		binary.LittleEndian.PutUint32(b[:], uint32(val))
		return plcWriteRaw(device, entry, b[:4])
	default: // 64
		binary.LittleEndian.PutUint64(b[:], val)
		return plcWriteRaw(device, entry, b[:8])
	}
}

// plcWriteFloat ports the Write<float>/Write<double> instantiations:
// decimal num_get parse, then the IEEE-754 little-endian bit pattern.
func plcWriteFloat(device *client.Client, entry symbolEntry, v string,
	bits int) int64 {
	if v == "" {
		logError("Write<T>() empty strings are not supported\n")
		return 1798
	}
	val, fail := numGetFloat(v, bits)
	if fail {
		logError("Write() parsing '" + v + "' failed\n")
		return 1798
	}
	var b [8]byte
	if bits == 32 {
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(float32(val)))
		return plcWriteRaw(device, entry, b[:4])
	}
	binary.LittleEndian.PutUint64(b[:], math.Float64bits(val))
	return plcWriteRaw(device, entry, b[:8])
}

// plcWriteString ports Write<std::string>: resize the value buffer to
// the symbol size (NUL-fill or truncate) and write it whole.
func plcWriteString(device *client.Client, entry symbolEntry,
	value string) int64 {
	buf := []byte(value)
	size := entry.header.size
	switch {
	case uint32(len(buf)) < size:
		buf = append(buf, make([]byte, size-uint32(len(buf)))...)
	case uint32(len(buf)) > size:
		buf = buf[:size]
	}
	return plcWriteRaw(device, entry, buf)
}

// plcWriteRaw sends the write request; failures return the status with
// NO log (C++ parity: the WriteReqEx status is returned unchecked).
func plcWriteRaw(device *client.Client, entry symbolEntry,
	data []byte) int64 {
	if err := device.Write(entry.header.iGroup, entry.header.iOffs, data); err != nil {
		return requestErr(err)
	}
	return 0
}

// showSymbols ports ShowSymbols: std::map iterates in sorted,
// byte-wise key order. Always returns 0.
func showSymbols(device *client.Client) int64 {
	entries := fetchSymbolEntries(device)
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		writeEntryJSON(entries[name])
	}
	return 0
}

// writeEntryJSON ports SymbolEntry::WriteAsJSON: hex fields use
// std::hex (lowercase, no padding); strings are emitted raw.
func writeEntryJSON(e symbolEntry) {
	h := &e.header
	fmt.Fprintf(os.Stdout, "{\n")
	fmt.Fprintf(os.Stdout, "  \"name\": \"%s\",\n", e.name)
	fmt.Fprintf(os.Stdout, "  \"typeName\": \"%s\",\n", e.typeName)
	fmt.Fprintf(os.Stdout, "  \"comment\": \"%s\",\n", e.comment)
	fmt.Fprintf(os.Stdout, "  \"entryLength\": %d,\n", h.entryLength)
	fmt.Fprintf(os.Stdout, "  \"iGroup\": \"0x%x\",\n", h.iGroup)
	fmt.Fprintf(os.Stdout, "  \"iOffs\": \"0x%x\",\n", h.iOffs)
	fmt.Fprintf(os.Stdout, "  \"size\": %d,\n", h.size)
	fmt.Fprintf(os.Stdout, "  \"dataType\": \"0x%x\",\n", h.dataType)
	fmt.Fprintf(os.Stdout, "  \"nameLength\": %d,\n", h.nameLength)
	fmt.Fprintf(os.Stdout, "  \"typeLength\": %d,\n", h.typeLength)
	fmt.Fprintf(os.Stdout, "  \"commentLength\": %d\n", h.commentLength)
	fmt.Fprintf(os.Stdout, "}\n")
}

// runPLC ports RunPLC: the device is constructed before the command
// pop, mirroring the C++ eager member init. Default port 851.
func runPLC(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	device := newClient(gw, netId, portOr(port, 851))
	defer device.Close()
	command := args.popString("plc command is missing")
	switch command {
	case "read-symbol":
		name := args.popString("Variable name is missing")
		return int(readSymbol(device, name))
	case "write-symbol":
		name := args.popString("Variable name is missing")
		value := args.popString("Value is missing")
		return int(writeSymbol(device, name, value))
	case "show-symbols":
		return int(showSymbols(device))
	}
	logError("RunPLC(): Unknown PLC command '" + command + "'\n")
	return -1
}
