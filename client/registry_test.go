package client

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Registry tests: the .REG codec mirrors the C++
// RegistryAccess parse/write quirks; the device API runs
// on the scripted fake router.

const regTestHeader = "Windows Registry Editor Version 5.00\n"

// regValueBlob builds an enumerated value record:
// name NUL + type u32LE + data.
func regValueBlob(name string, typ uint32, data []byte) []byte {
	b := append([]byte(name), 0)
	var tb [4]byte
	binary.LittleEndian.PutUint32(tb[:], typ)
	b = append(b, tb[:]...)
	return append(b, data...)
}

// regKeyBlob builds an enumerated key record: name + NUL.
func regKeyBlob(name string) []byte {
	return append([]byte(name), 0)
}

// notFoundResp ends an enumeration like the device does.
func notFoundResp() *fakeResp {
	return &fakeResp{payload: rwDataPayload(ads.ErrDeviceNotFound.Code, nil)}
}

func TestVerifyRegFileSimple(t *testing.T) {
	// The vendored simple.reg is the C++ adstool ground
	// truth: Verify must re-render it byte-for-byte.
	data, err := os.ReadFile("../internal/third_party/ADS/tools/test-data/simple.reg")
	if err != nil {
		t.Fatalf("read simple.reg: %v", err)
	}
	got, err := VerifyRegFile(data)
	if err != nil {
		t.Fatalf("VerifyRegFile: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("Verify output differs from input:\nwant %q\ngot  %q", data, got)
	}

	entries, err := ParseRegFile(data)
	if err != nil {
		t.Fatalf("ParseRegFile: %v", err)
	}
	// 4 keys (Test, Sub, Sub2, SubSub) + 10 values.
	if len(entries) != 14 {
		t.Fatalf("entry count = %d, want 14", len(entries))
	}
	keys, values := 0, 0
	for _, e := range entries {
		if e.IsKey() {
			keys++
		} else {
			values++
		}
	}
	if keys != 4 || values != 10 {
		t.Errorf("keys = %d, values = %d; want 4 and 10", keys, values)
	}
}

func TestParseRegFileDwordQuirk(t *testing.T) {
	// C++ stores the parsed number little-endian but
	// re-exports it big-endian: 0000002a -> 2a000000.
	in := regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=dword:0000002a\n"
	entries, err := ParseRegFile([]byte(in))
	if err != nil {
		t.Fatalf("ParseRegFile: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entry count = %d, want 2", len(entries))
	}
	v := entries[1]
	if v.Type != RegDWORD || v.DataLen != 4 {
		t.Fatalf("value = type %d len %d, want REG_DWORD len 4", v.Type, v.DataLen)
	}
	data := v.Buffer[len(v.Buffer)-4:]
	if data[0] != 0x2a || data[1] != 0 || data[2] != 0 || data[3] != 0 {
		t.Errorf("stored data = % x, want 2a 00 00 00", data)
	}
	out, err := v.Write()
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if want := "\"a\"=dword:2a000000\n"; string(out) != want {
		t.Errorf("Write = %q, want %q", out, want)
	}
}

func TestParseRegFileDefaultAndEscapes(t *testing.T) {
	in := regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n" +
		"@=\"def\\\"ault\"\n" +
		"\"na\\\\me\"=\"va\\\\lue\"\n"
	entries, err := ParseRegFile([]byte(in))
	if err != nil {
		t.Fatalf("ParseRegFile: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entry count = %d, want 3", len(entries))
	}
	// The default value keeps an empty name.
	if entries[1].Buffer[0] != 0 {
		t.Errorf("default name = %q, want empty", entries[1].Buffer)
	}
	// Buffer: name NUL + type LE32 + data.
	if entries[1].DataLen != 9 {
		t.Errorf("default data len = %d, want 9", entries[1].DataLen)
	}
	if string(entries[1].Buffer[5:]) != "def\"ault\x00" {
		t.Errorf("default data = % x, want def\"ault NUL", entries[1].Buffer[5:])
	}
	// Backslashes and quotes round trip unescaped.
	if !strings.Contains(string(entries[2].Buffer), "na\\me") {
		t.Errorf("value name = %q, want na\\me", entries[2].Buffer)
	}
}

func TestParseRegFileErrors(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"empty", "", "missing version header"},
		{"bad header", "Wrong Header\n", "found version header"},
		{"utf16 bom", "\xff\xfe" + regTestHeader, "UTF-16 BOM"},
		{"crlf", "Windows Registry Editor Version 5.00\r\n", "carriage return"},
		{"value without key", regTestHeader + "\"a\"=dword:1\n", "missing associated key"},
		{"value under delete key",
			regTestHeader + "[-HKEY_LOCAL_MACHINE\\K]\n\"a\"=dword:1\n",
			"associated key will be deleted"},
		{"unknown hive", regTestHeader + "[NOTAHIVE\\K]\n", "could not find supported hive"},
		{"bad value line", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\nbad\n", "missing value definition"},
		{"unclosed name", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"unclosed=dword:1\n",
			"missing closing quotation mark for value"},
		{"bad data class", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=weird:1\n",
			"invalid data class definition"},
		{"double comma", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex:01,,02\n",
			"two subsequent commas"},
		{"bad hex digit", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex:0g,01\n",
			"invalid hex character"},
		{"continuation no indent", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex:01,\\\n02\n",
			"two spaces"},
		{"continuation not last char", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex:01,\\ x\n",
			"last character in line"},
		{"continuation missing", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex:01,\\",
			"next line is missing"},
		{"missing comma", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex:0102\n",
			"two subsequent values"},
		{"dword too long", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=dword:123456789\n",
			"too long"},
		{"dword no data", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=dword:\n", "no data"},
		{"dword bad digit", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=dword:12g45678\n",
			"invalid hex character in dword"},
		{"qword short", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex(b):01,02\n",
			"not enough data bytes for REG_QWORD"},
		{"none with data", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=hex(0):01\n",
			"non-empty but type is REG_NONE"},
		{"bad escape in name", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\\bx\"=dword:1\n",
			"not escapable char"},
		{"bad escape in data", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=\"x\\by\"\n",
			"not escapable char"},
		{"unclosed data quote", regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=\"x\n",
			"missing closing quotation mark"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseRegFile([]byte(tc.in))
			if err == nil {
				t.Fatalf("ParseRegFile(%q): expected error", tc.in)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestEnumerateRegistryValues(t *testing.T) {
	key := RegistryEntry{
		Hive:   ads.IGrpRegHKeyLocalMachine,
		Buffer: []byte("Software\\Test\x00"),
		KeyLen: 14,
	}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, offset, readSize, _, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpRegHKeyLocalMachine {
			return nil
		}
		if readSize != 0x800 {
			t.Errorf("readSize = %#x, want 0x800", readSize)
		}
		if string(writeData) != string(key.Buffer) {
			t.Errorf("write data = %q, want the key path", writeData)
		}
		switch offset {
		case ads.RegFlagEnumValueVTD:
			return &fakeResp{payload: rwDataPayload(0, regValueBlob("Alpha", RegSZ, []byte("one\x00")))}
		case ads.RegFlagEnumValueVTD + 1:
			return &fakeResp{payload: rwDataPayload(0, regValueBlob("Zeta", RegDWORD, []byte{0x2a, 0, 0, 0}))}
		default:
			return notFoundResp()
		}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	entries, err := c.EnumerateRegistry(key, ads.RegFlagEnumValueVTD, 0x800)
	if err != nil {
		t.Fatalf("EnumerateRegistry: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entry count = %d, want 2", len(entries))
	}
	if entries[0].Type != RegSZ || entries[0].DataLen != 4 {
		t.Errorf("first = type %d len %d, want REG_SZ len 4", entries[0].Type, entries[0].DataLen)
	}
	if entries[1].Type != RegDWORD || entries[1].DataLen != 4 {
		t.Errorf("second = type %d len %d, want REG_DWORD len 4", entries[1].Type, entries[1].DataLen)
	}
}

func TestEnumerateRegistryKeys(t *testing.T) {
	key := RegistryEntry{
		Hive:   ads.IGrpRegHKeyLocalMachine,
		Buffer: []byte("Software\x00"),
		KeyLen: 9,
	}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, offset, readSize, _, _ := parseReadWriteReq(t, payload)
		if group != ads.IGrpRegHKeyLocalMachine {
			return nil
		}
		if readSize != 0x400 {
			t.Errorf("readSize = %#x, want 0x400", readSize)
		}
		switch offset {
		case 0:
			return &fakeResp{payload: rwDataPayload(0, regKeyBlob("SubA"))}
		case 1:
			return &fakeResp{payload: rwDataPayload(0, regKeyBlob("SubB"))}
		default:
			return notFoundResp()
		}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	entries, err := c.EnumerateRegistry(key, ads.RegFlagEnumKeys, 0x400)
	if err != nil {
		t.Fatalf("EnumerateRegistry: %v", err)
	}
	if len(entries) != 2 || !entries[0].IsKey() || !entries[1].IsKey() {
		t.Fatalf("entries = %+v, want two keys", entries)
	}
	if string(entries[0].Buffer) != "SubA\x00" || string(entries[1].Buffer) != "SubB\x00" {
		t.Errorf("key names = %q, %q; want SubA, SubB", entries[0].Buffer, entries[1].Buffer)
	}
}

func TestEnumerateRegistryErrorPropagates(t *testing.T) {
	key := RegistryEntry{
		Hive:   ads.IGrpRegHKeyLocalMachine,
		Buffer: []byte("Software\x00"),
		KeyLen: 9,
	}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, _, _, _, _ := parseReadWriteReq(t, payload)
		if group != ads.IGrpRegHKeyLocalMachine {
			return nil
		}
		// A device error other than the enumerator.
		return &fakeResp{payload: rwDataPayload(ads.ErrDeviceInvalidParam.Code, nil)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.EnumerateRegistry(key, ads.RegFlagEnumKeys, 0x400)
	if !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("err = %v, want ErrDeviceInvalidParam", err)
	}
}

func TestExportRegistry(t *testing.T) {
	// Root with two values and two children. The C++
	// reverses sibling order at the queue front; the
	// export must show SubB before SubA.
	root := `SOFTWARE\E2E`
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, offset, _, _, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpRegHKeyLocalMachine {
			return nil
		}
		path := strings.TrimSuffix(string(writeData), "\x00")
		flag := offset & ads.RegFlagEnumValueMask
		switch {
		case path == root && flag == ads.RegFlagEnumValueVTD:
			switch offset {
			case ads.RegFlagEnumValueVTD:
				return &fakeResp{payload: rwDataPayload(0, regValueBlob("Alpha", RegSZ, []byte("one\x00")))}
			case ads.RegFlagEnumValueVTD + 1:
				return &fakeResp{payload: rwDataPayload(0, regValueBlob("Zeta", RegDWORD, []byte{0x2a, 0, 0, 0}))}
			default:
				return notFoundResp()
			}
		case path == root && flag == ads.RegFlagEnumKeys:
			switch offset {
			case 0:
				return &fakeResp{payload: rwDataPayload(0, regKeyBlob("SubA"))}
			case 1:
				return &fakeResp{payload: rwDataPayload(0, regKeyBlob("SubB"))}
			default:
				return notFoundResp()
			}
		case path == root+`\SubA` && flag == ads.RegFlagEnumValueVTD && offset == ads.RegFlagEnumValueVTD:
			return &fakeResp{payload: rwDataPayload(0, regValueBlob("Bin", RegBinary, []byte{1, 2, 3}))}
		}
		return notFoundResp()
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	got, err := c.ExportRegistry(`HKEY_LOCAL_MACHINE\SOFTWARE\E2E`)
	if err != nil {
		t.Fatalf("ExportRegistry: %v", err)
	}
	want := regTestHeader +
		"\n[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E]\n" +
		"\"Alpha\"=\"one\"\n" +
		"\"Zeta\"=dword:2a000000\n" +
		"\n[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubB]\n" +
		"\n[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubA]\n" +
		"\"Bin\"=hex:01,02,03\n" +
		"\n"
	if string(got) != want {
		t.Errorf("export =\n%q\nwant\n%q", got, want)
	}
}

func TestImportRegistry(t *testing.T) {
	in := regTestHeader +
		"[HKEY_LOCAL_MACHINE\\SOFTWARE\\Imp]\n" +
		"\"Str\"=\"val\"\n" +
		"\n" +
		"[-HKEY_LOCAL_MACHINE\\SOFTWARE\\Gone]\n"

	var writes [][2]uint32
	var datas [][]byte
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdWrite {
			return nil
		}
		group, offset, _, data := parseWriteReq(t, payload)
		writes = append(writes, [2]uint32{group, offset})
		datas = append(datas, append([]byte(nil), data...))
		switch group {
		case ads.IGrpRegHKeyLocalMachine:
			return &fakeResp{payload: resultPayload(0)}
		case ads.IGrpRegDeleteLocalMachine:
			// The key is already gone: the import must
			// tolerate the invalid-key status.
			return &fakeResp{payload: resultPayload(regInvalidKeyCode)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	if err := c.ImportRegistry([]byte(in)); err != nil {
		t.Fatalf("ImportRegistry: %v", err)
	}
	if len(writes) != 2 {
		t.Fatalf("write count = %d, want 2", len(writes))
	}
	// Value write: hive, offset 0, path NUL + name NUL +
	// type LE32 + data.
	wantVal := append([]byte("SOFTWARE\\Imp\x00Str\x00"), 1, 0, 0, 0)
	wantVal = append(wantVal, 'v', 'a', 'l', 0)
	if writes[0] != [2]uint32{ads.IGrpRegHKeyLocalMachine, 0} {
		t.Errorf("value write = %+v, want the hive at offset 0", writes[0])
	}
	if string(datas[0]) != string(wantVal) {
		t.Errorf("value data = %q, want %q", datas[0], wantVal)
	}
	// Delete write: the delete hive, path NUL.
	if writes[1] != [2]uint32{ads.IGrpRegDeleteLocalMachine, 0} {
		t.Errorf("delete write = %+v, want the delete hive", writes[1])
	}
	if string(datas[1]) != "SOFTWARE\\Gone\x00" {
		t.Errorf("delete data = %q, want the key path", datas[1])
	}
}

func TestImportRegistryErrors(t *testing.T) {
	in := regTestHeader + "[HKEY_LOCAL_MACHINE\\K]\n\"a\"=dword:1\n"

	t.Run("value write fails", func(t *testing.T) {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId != ads.CmdWrite {
				return nil
			}
			return &fakeResp{payload: resultPayload(5)}
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		err := c.ImportRegistry([]byte(in))
		if err == nil || !strings.Contains(err.Error(), "failed to write registry value") {
			t.Errorf("err = %v, want a failed-value error", err)
		}
	})

	t.Run("delete fails", func(t *testing.T) {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId != ads.CmdWrite {
				return nil
			}
			return &fakeResp{payload: resultPayload(5)}
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		del := regTestHeader + "[-HKEY_LOCAL_MACHINE\\K]\n"
		err := c.ImportRegistry([]byte(del))
		if err == nil || !strings.Contains(err.Error(), "failed to delete registry key") {
			t.Errorf("err = %v, want a failed-delete error", err)
		}
	})

	t.Run("header only", func(t *testing.T) {
		c := newFakeClient(t, time.Second, silentHandler)
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		if err := c.ImportRegistry([]byte(regTestHeader)); err != nil {
			t.Errorf("ImportRegistry(header only) = %v, want nil", err)
		}
	})
}

func TestRegistryEntryWriteErrors(t *testing.T) {
	// An unknown hive cannot be rendered.
	e := RegistryEntry{Hive: 999, Buffer: []byte("K\x00"), KeyLen: 2}
	if _, err := e.Write(); err == nil {
		t.Error("Write: expected an unknown-hive error")
	}
	// A value with a data length past the buffer fails.
	e = RegistryEntry{Hive: ads.IGrpRegHKeyLocalMachine, Buffer: []byte("a\x00"), Type: RegSZ, DataLen: 9}
	if _, err := e.Write(); err == nil {
		t.Error("Write: expected a data-length error")
	}
}
