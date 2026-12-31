package client

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Registry value types (wrap_registry.h).
const (
	RegNone     uint32 = 0
	RegSZ       uint32 = 1
	RegExpandSZ uint32 = 2
	RegBinary   uint32 = 3
	RegDWORD    uint32 = 4
	RegMultiSZ  uint32 = 7
	RegQWORD    uint32 = 11
)

// regFileHeader is the required first line of a .REG file.
const regFileHeader = "Windows Registry Editor Version 5.00"

// regHiveNames maps registry hives to their .REG text form.
var regHiveNames = map[uint32]string{
	ads.IGrpRegHKeyLocalMachine:   `HKEY_LOCAL_MACHINE\`,
	ads.IGrpRegHKeyCurrentUser:    `HKEY_CURRENT_USER\`,
	ads.IGrpRegHKeyClassesRoot:    `HKEY_CLASSES_ROOT\`,
	ads.IGrpRegDeleteLocalMachine: `-HKEY_LOCAL_MACHINE\`,
	ads.IGrpRegDeleteCurrentUser:  `-HKEY_CURRENT_USER\`,
	ads.IGrpRegDeleteClassesRoot:  `-HKEY_CLASSES_ROOT\`,
}

// RegistryEntry is one parsed .REG record: a key or a value.
// A key carries its path NUL-terminated in Buffer with
// KeyLen > 0; a value carries name NUL + type u32LE + data.
type RegistryEntry struct {
	Hive    uint32 // ads.IGrpReg* hive index group
	Buffer  []byte // key path+NUL, or value name/type/data
	KeyLen  int    // key path length incl. NUL; 0 for values
	Type    uint32 // value type (Reg*)
	DataLen int    // value data length in bytes
}

// IsKey reports whether the entry is a registry key.
func (e RegistryEntry) IsKey() bool { return e.KeyLen > 0 }

// IsForDeletion reports whether the entry deletes its key.
func (e RegistryEntry) IsForDeletion() bool {
	switch e.Hive {
	case ads.IGrpRegDeleteLocalMachine, ads.IGrpRegDeleteCurrentUser,
		ads.IGrpRegDeleteClassesRoot:
		return true
	}
	return false
}

// regTypeMapping pairs a .REG data prefix with its type.
type regTypeMapping struct {
	prefix string
	typ    uint32
}

// regTypeOrder lists data prefixes by type value, the
// order the C++ g_RegTypeMapping map iterates in.
var regTypeOrder = []regTypeMapping{
	{"=hex(0):", RegNone},
	{"=\"", RegSZ},
	{"=hex(2):", RegExpandSZ},
	{"=hex:", RegBinary},
	{"=dword:", RegDWORD},
	{"=hex(7):", RegMultiSZ},
	{"=hex(b):", RegQWORD},
}

// regTypePrefix returns the .REG data prefix for a type.
func regTypePrefix(typ uint32) (string, bool) {
	for _, m := range regTypeOrder {
		if m.typ == typ {
			return m.prefix, true
		}
	}
	return "", false
}

// getRegHive splits a hive-prefixed path into its hive and
// the offset of the path after the hive's backslash.
func getRegHive(key string) (uint32, int, error) {
	for hive, name := range regHiveNames {
		if strings.HasPrefix(key, name) {
			return hive, strings.IndexByte(key, '\\') + 1, nil
		}
	}
	return 0, 0, fmt.Errorf("client: could not find supported hive in %q", key)
}

// newRegKeyEntry builds a key entry from a hive-prefixed path.
func newRegKeyEntry(line string) (RegistryEntry, error) {
	hive, keyOffset, err := getRegHive(line)
	if err != nil {
		return RegistryEntry{}, err
	}
	buffer := make([]byte, 0, len(line)-keyOffset+1)
	buffer = append(buffer, line[keyOffset:]...)
	buffer = append(buffer, 0)
	return RegistryEntry{Hive: hive, Buffer: buffer, KeyLen: len(buffer)}, nil
}

// newRegEntryFromBuffer decodes one enumerated record: a
// NUL-terminated name, then type+data for value entries.
func newRegEntryFromBuffer(buffer []byte, hive, regFlag uint32) (RegistryEntry, error) {
	stringLen := len(buffer) + 1
	if i := bytes.IndexByte(buffer, 0); i >= 0 {
		stringLen = i + 1
	}
	if len(buffer) < stringLen {
		return RegistryEntry{}, errors.New("client: missing string terminator for value or key")
	}
	if len(buffer) == stringLen {
		if regFlag != ads.RegFlagEnumKeys {
			return RegistryEntry{}, fmt.Errorf("client: got registry key from network, but expected flag %#x", regFlag)
		}
		return RegistryEntry{Hive: hive, Buffer: buffer, KeyLen: stringLen}, nil
	}
	if regFlag != ads.RegFlagEnumValueVTD {
		return RegistryEntry{}, errors.New("client: got registry value from network, but expected the VTD flag")
	}
	bytesLeft := len(buffer) - stringLen
	if bytesLeft < 4 {
		return RegistryEntry{}, errors.New("client: not enough bytes for type left")
	}
	typ := binary.LittleEndian.Uint32(buffer[stringLen : stringLen+4])
	dataLen := bytesLeft - 4
	if err := verifyRegDataLen(typ, dataLen); err != nil {
		return RegistryEntry{}, err
	}
	return RegistryEntry{Hive: hive, Buffer: buffer, Type: typ, DataLen: dataLen}, nil
}

// verifyRegDataLen enforces the .REG data-length rules
// (RegistryAccess.cpp VerifyDataLen).
func verifyRegDataLen(typ uint32, dataLen int) error {
	switch typ {
	case RegNone:
		if dataLen != 0 {
			return errors.New("client: data is non-empty but type is REG_NONE")
		}
	case RegSZ, RegExpandSZ, RegBinary, RegMultiSZ:
		// Any length accepted, as by the client.
	case RegDWORD:
		if dataLen != 4 {
			return errors.New("client: not enough data bytes for REG_DWORD")
		}
	case RegQWORD:
		if dataLen != 8 {
			return errors.New("client: not enough data bytes for REG_QWORD")
		}
	default:
		return fmt.Errorf("client: unsupported type %d", typ)
	}
	return nil
}

// ParseRegFile parses .REG text into registry entries,
// mirroring RegFileParse (RegistryAccess.cpp).
func ParseRegFile(data []byte) ([]RegistryEntry, error) {
	if len(data) == 0 {
		return nil, regLineErr(errors.New("missing version header"), 1)
	}
	p := &regParser{lines: strings.Split(string(data), "\n")}
	if hasUTF16BOM(p.lines[0]) {
		return nil, regLineErr(errors.New("UTF-16 BOM detected! Please ensure UTF-8 content or remove the BOM; iconv converts UTF-16 files"), 1)
	}
	if strings.HasSuffix(p.lines[0], "\r") {
		return nil, regLineErr(errors.New("carriage return detected! Please use \\n (LF) line endings instead of \\r\\n (CRLF); dos2unix converts the file"), 1)
	}
	if p.lines[0] != regFileHeader {
		return nil, regLineErr(fmt.Errorf("found version header %q expected %q", p.lines[0], regFileHeader), 1)
	}
	p.idx = 1 // the version header is consumed
	return p.parse()
}

// regParser walks .REG file lines. Hex-data continuations
// consume further lines from the same cursor, as the C++
// getline-on-the-same-stream does.
type regParser struct {
	lines []string // all lines, header first, '\n' stripped
	idx   int      // next line to consume
}

// hasUTF16BOM reports a UTF-16 byte-order mark prefix.
func hasUTF16BOM(line string) bool {
	if len(line) < 2 {
		return false
	}
	return (line[0] == 0xFF && line[1] == 0xFE) ||
		(line[0] == 0xFE && line[1] == 0xFF)
}

// regLineErr annotates a parse error with its line number.
func regLineErr(err error, lineNo int) error {
	return fmt.Errorf("client: invalid file format: %v in line %d", err, lineNo)
}

// parse walks the file body after the version header.
func (p *regParser) parse() ([]RegistryEntry, error) {
	var entries []RegistryEntry
	keyIsMissing := true
	keyIsForDeletion := false
	for p.idx < len(p.lines) {
		line := p.lines[p.idx]
		p.idx++
		lineNo := p.idx
		if line == "" || line[0] == ';' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			entry, err := newRegKeyEntry(line[1 : len(line)-1])
			if err != nil {
				return nil, regLineErr(err, lineNo)
			}
			entries = append(entries, entry)
			keyIsMissing = false
			keyIsForDeletion = entry.IsForDeletion()
			continue
		}
		if keyIsMissing {
			return nil, regLineErr(errors.New("missing associated key"), lineNo)
		}
		value, err := p.parseValue(line, lineNo)
		if err != nil {
			return nil, err
		}
		if keyIsForDeletion {
			return nil, regLineErr(errors.New("associated key will be deleted"), lineNo)
		}
		entries = append(entries, value)
	}
	return entries, nil
}

// parseValue parses one value line: name, then typed data.
func (p *regParser) parseValue(line string, lineNo int) (RegistryEntry, error) {
	var value RegistryEntry
	it := 0
	switch {
	case line[0] == '@':
		// (Default) value: the name stays empty.
	case line[0] != '"':
		return value, regLineErr(errors.New("missing value definition (use quotation marks or @ for (Default))"), lineNo)
	default:
		var err error
		it, err = parseRegValueName(&value, line)
		if err != nil {
			return value, regLineErr(err, lineNo)
		}
	}
	// Terminate the name, then step over the character
	// following the closing quote (the '=' sign).
	value.Buffer = append(value.Buffer, 0)
	it++

	rest := line[it:]
	for _, m := range regTypeOrder {
		if !strings.HasPrefix(rest, m.prefix) {
			continue
		}
		var tb [4]byte
		binary.LittleEndian.PutUint32(tb[:], m.typ)
		value.Buffer = append(value.Buffer, tb[:]...)
		value.Type = m.typ
		var err error
		switch m.typ {
		case RegSZ:
			err = parseRegStringData(&value, []byte(rest[len(m.prefix):]))
		case RegDWORD:
			err = parseRegDwordData(&value, rest[len(m.prefix):])
		default:
			err = p.parseRegHexData(&value, []byte(rest[len(m.prefix):]))
		}
		if err != nil {
			return value, regLineErr(err, lineNo)
		}
		return value, nil
	}
	head := rest
	if len(head) > 12 {
		head = head[:12]
	}
	return value, regLineErr(fmt.Errorf("invalid data class definition %q", head), lineNo)
}

// parseRegValueName copies a quoted value name into the
// entry, resolving \" and \\ escapes. It returns the index
// of the closing quote.
func parseRegValueName(value *RegistryEntry, line string) (int, error) {
	for it := 1; it < len(line); it++ {
		c := line[it]
		if c == '"' {
			return it, nil
		}
		if c == '\\' {
			it++
			if it >= len(line) || (line[it] != '\\' && line[it] != '"') {
				return 0, errors.New("found escape character in front of not escapable char")
			}
		}
		value.Buffer = append(value.Buffer, line[it])
	}
	return 0, errors.New("missing closing quotation mark for value")
}

// parseRegStringData copies REG_SZ data up to the closing
// quote, resolving escapes, and appends the NUL terminator.
func parseRegStringData(value *RegistryEntry, rest []byte) error {
	i := 0
	for i+1 < len(rest) && rest[i] != 0 && rest[i+1] != 0 {
		if rest[i] == '\\' {
			i++
			if i >= len(rest) || (rest[i] != '\\' && rest[i] != '"') {
				return errors.New("found escape character in front of not escapable char")
			}
		}
		value.Buffer = append(value.Buffer, rest[i])
		value.DataLen++
		i++
	}
	if i >= len(rest) || rest[i] != '"' {
		return errors.New("missing closing quotation mark")
	}
	value.Buffer = append(value.Buffer, 0)
	value.DataLen++
	return nil
}

// parseRegDwordData parses up to 8 hex digits into a
// little-endian REG_DWORD (C++ ParseDwordData). Strict on
// non-hex digits, where the C++ stream parse silently
// truncates — a documented deviation.
func parseRegDwordData(value *RegistryEntry, rest string) error {
	if rest == "" {
		return errors.New("invalid dword hex character length (no data)")
	}
	if len(rest) > 8 {
		return errors.New("invalid dword hex character length (too long)")
	}
	var v uint32
	for i := 0; i < len(rest); i++ {
		if !isHexDigit(rest[i]) {
			return errors.New("invalid hex character in dword")
		}
		v = v<<4 | uint32(hexVal(rest[i]))
	}
	var tb [4]byte
	binary.LittleEndian.PutUint32(tb[:], v)
	value.Buffer = append(value.Buffer, tb[:]...)
	value.DataLen += 4
	return nil
}

// parseRegHexData parses comma-separated hex pairs; a
// trailing backslash continues on the next file line.
func (p *regParser) parseRegHexData(value *RegistryEntry, rest []byte) error {
	i := 0
	for i < len(rest) {
		if rest[i] == ',' {
			i++
			if i < len(rest) && rest[i] == ',' {
				return errors.New("two subsequent commas")
			}
			continue
		}
		if rest[i] == '\\' {
			i++
			if i < len(rest) {
				return errors.New("data continuation line should be the last character in line")
			}
			next, err := p.nextContinuation()
			if err != nil {
				return err
			}
			if !strings.HasPrefix(next, "  ") {
				return errors.New("data continuation line should start with two spaces")
			}
			rest = []byte(next[2:])
			i = 0
		}
		if i+1 >= len(rest) || !isHexDigit(rest[i]) || !isHexDigit(rest[i+1]) {
			return errors.New("invalid hex character")
		}
		b := hexVal(rest[i])<<4 | hexVal(rest[i+1])
		value.Buffer = append(value.Buffer, b)
		value.DataLen++
		i += 2
		if i < len(rest) && rest[i] != ',' {
			return errors.New("two subsequent values")
		}
	}
	return verifyRegDataLen(value.Type, value.DataLen)
}

// nextContinuation consumes the next file line for hex
// data continuation (the C++ getline on the same stream).
func (p *regParser) nextContinuation() (string, error) {
	if p.idx >= len(p.lines) {
		return "", errors.New("data continuation line next line is missing")
	}
	line := p.lines[p.idx]
	p.idx++
	return line, nil
}

// isHexDigit reports a hexadecimal digit character.
func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// hexVal returns the value of a hexadecimal digit.
func hexVal(c byte) byte {
	if c <= '9' {
		return c - '0'
	}
	if c >= 'a' {
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

// VerifyRegFile re-renders .REG text from its parsed form
// without touching a device (RegistryAccess::Verify).
func VerifyRegFile(data []byte) ([]byte, error) {
	entries, err := ParseRegFile(data)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString(regFileHeader)
	out.WriteByte('\n')
	for _, e := range entries {
		b, err := e.Write()
		if err != nil {
			return nil, err
		}
		out.Write(b)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// Write renders the entry as .REG text: a bracketed key
// line or a quoted value line. The quirks of
// RegistryEntry::Write are preserved — the DWORD byte
// order and the 25-pair hex line wrap.
func (e RegistryEntry) Write() ([]byte, error) {
	if e.KeyLen > 0 {
		hive, ok := regHiveNames[e.Hive]
		if !ok {
			return nil, fmt.Errorf("client: unknown registry hive %d", e.Hive)
		}
		return []byte("\n[" + hive + nulString(e.Buffer) + "]\n"), nil
	}
	if e.DataLen > len(e.Buffer) {
		return nil, fmt.Errorf("client: registry entry data length %d exceeds buffer %d", e.DataLen, len(e.Buffer))
	}
	var out bytes.Buffer
	currentPos := 0
	if len(e.Buffer) == 0 || e.Buffer[0] == 0 {
		out.WriteByte('@')
		currentPos = 1
	} else {
		currentPos += writeRegEscaped(&out, e.Buffer, true)
	}
	prefix, ok := regTypePrefix(e.Type)
	if !ok {
		return nil, fmt.Errorf("client: unsupported registry type %d", e.Type)
	}
	out.WriteString(prefix)
	currentPos += len(prefix)

	switch e.Type {
	case RegSZ:
		writeRegEscaped(&out, e.Buffer[len(e.Buffer)-e.DataLen:], false)
	case RegDWORD:
		if len(e.Buffer) < 4 {
			return nil, errors.New("client: registry entry buffer too short for REG_DWORD")
		}
		var val uint32
		for _, b := range e.Buffer[len(e.Buffer)-4:] {
			val = val<<8 | uint32(b)
		}
		fmt.Fprintf(&out, "%08x", val)
	default:
		if e.DataLen > 0 {
			writeRegHexData(&out, e.Buffer[len(e.Buffer)-e.DataLen:], &currentPos)
		}
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// writeRegEscaped writes a NUL-terminated run as quoted,
// backslash-escaped text; it returns the column count.
func writeRegEscaped(out *bytes.Buffer, data []byte, addOpeningQuote bool) int {
	count := 0
	if addOpeningQuote {
		out.WriteByte('"')
		count++
	}
	for _, c := range data {
		if c == 0 {
			break
		}
		if c == '\\' || c == '"' {
			out.WriteByte('\\')
			count++
		}
		out.WriteByte(c)
		count++
	}
	out.WriteByte('"')
	return count + 1
}

// writeRegHexData writes hex pairs Windows-style: 25 pairs
// per line, continued with a backslash and two spaces.
func writeRegHexData(out *bytes.Buffer, data []byte, currentPos *int) {
	const lineWrap = 25*3 + 1
	fmt.Fprintf(out, "%02x", data[0])
	for i := 1; i < len(data); i++ {
		out.WriteByte(',')
		*currentPos++
		if *currentPos >= lineWrap {
			out.WriteString("\\\n  ")
			*currentPos = 2
		}
		fmt.Fprintf(out, "%02x", data[i])
		*currentPos += 2
	}
}
