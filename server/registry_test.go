package server

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// regValBuf builds an import value buffer: path NUL,
// name NUL, type u32LE, data.
func regValBuf(path, name string, vtype uint32, data []byte) []byte {
	b := append([]byte(path), 0)
	b = append(b, name...)
	b = append(b, 0)
	tb := make([]byte, 4)
	binary.LittleEndian.PutUint32(tb, vtype)
	b = append(b, tb...)
	return append(b, data...)
}

// regKeyBuf builds an enumerate/key buffer: path + NUL.
func regKeyBuf(path string) []byte { return append([]byte(path), 0) }

// regWrite sends one import write to a hive group and
// returns the result code.
func regWrite(t *testing.T, s *Server, hive uint32, data []byte) uint32 {
	t.Helper()
	_, resp := call(t, s, ads.CmdWrite, readPayload(hive, 0, uint32(len(data)), data...))
	return u32At(resp, 0)
}

// regEnumResp sends one enumeration step and returns the
// raw response (success payload or 8-byte error).
func regEnumResp(t *testing.T, s *Server, hive, flag, index uint32, path string, readSize uint32) []byte {
	t.Helper()
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(hive, flag|index, readSize, regKeyBuf(path)...))
	return resp
}

// TestRegistryEnumerateEmptyKey rejects enumeration of a
// key that was never created with DEVICE_NOT_FOUND.
func TestRegistryEnumerateEmptyKey(t *testing.T) {
	s := testServer(t)
	resp := regEnumResp(t, s, ads.IGrpRegHKeyLocalMachine, ads.RegFlagEnumKeys, 0, "Software", 0x400)
	if code := u32At(resp, 0); code != ads.ErrDeviceNotFound.Code {
		t.Errorf("code = 0x%04X, want 0x%04X", code, ads.ErrDeviceNotFound.Code)
	}
}

// TestRegistryImportAndEnumerate writes one value, then
// walks the key tree: child keys under the root, values
// under the leaf, and exhaustion past the end.
func TestRegistryImportAndEnumerate(t *testing.T) {
	s := testServer(t)
	dword := []byte{0x2a, 0, 0, 0} // LE 42
	if code := regWrite(t, s, ads.IGrpRegHKeyLocalMachine,
		regValBuf(`Software\Test`, "Count", regDWORD, dword)); code != 0 {
		t.Fatalf("import: code = 0x%X, want 0", code)
	}

	// Root child keys: "Software" at index 0, none at 1.
	resp := regEnumResp(t, s, ads.IGrpRegHKeyLocalMachine, ads.RegFlagEnumKeys, 0, "", 0x400)
	data := readData(t, resp)
	if string(data) != "Software\x00" {
		t.Errorf("child[0] = %q, want %q", data, "Software\x00")
	}
	resp = regEnumResp(t, s, ads.IGrpRegHKeyLocalMachine, ads.RegFlagEnumKeys, 1, "", 0x400)
	if code := u32At(resp, 0); code != ads.ErrDeviceNotFound.Code {
		t.Errorf("child[1] code = 0x%04X, want 0x%04X", code, ads.ErrDeviceNotFound.Code)
	}

	// Leaf values: "Count" with DWORD 42 at index 0.
	resp = regEnumResp(t, s, ads.IGrpRegHKeyLocalMachine, ads.RegFlagEnumValueVTD, 0, `Software\Test`, 0x800)
	data = readData(t, resp)
	want := append([]byte("Count\x00"), 0x04, 0, 0, 0, 0x2a, 0, 0, 0)
	if !bytes.Equal(data, want) {
		t.Errorf("value[0] = % X, want % X", data, want)
	}
	resp = regEnumResp(t, s, ads.IGrpRegHKeyLocalMachine, ads.RegFlagEnumValueVTD, 1, `Software\Test`, 0x800)
	if code := u32At(resp, 0); code != ads.ErrDeviceNotFound.Code {
		t.Errorf("value[1] code = 0x%04X, want 0x%04X", code, ads.ErrDeviceNotFound.Code)
	}
}

// TestRegistryValueSortOrder checks enumeration order:
// by name, with the default (empty) value first.
func TestRegistryValueSortOrder(t *testing.T) {
	s := testServer(t)
	hive := ads.IGrpRegHKeyLocalMachine
	regWrite(t, s, hive, regValBuf(`K`, "Zeta", regDWORD, []byte{1, 0, 0, 0}))
	regWrite(t, s, hive, regValBuf(`K`, "alpha", regDWORD, []byte{2, 0, 0, 0}))
	regWrite(t, s, hive, regValBuf(`K`, "", regDWORD, []byte{3, 0, 0, 0}))

	want := []string{"\x00", "Zeta\x00", "alpha\x00"}
	for i, w := range want {
		resp := regEnumResp(t, s, hive, ads.RegFlagEnumValueVTD, uint32(i), `K`, 0x800)
		data := readData(t, resp)
		name := data[:bytes.IndexByte(data, 0)+1]
		if string(name) != w {
			t.Errorf("value[%d] name = %q, want %q", i, name, w)
		}
	}
}

// TestRegistryValueReplace checks that a second write to
// the same name replaces the first value.
func TestRegistryValueReplace(t *testing.T) {
	s := testServer(t)
	hive := ads.IGrpRegHKeyLocalMachine
	regWrite(t, s, hive, regValBuf(`K`, "V", regDWORD, []byte{1, 0, 0, 0}))
	regWrite(t, s, hive, regValBuf(`K`, "V", regDWORD, []byte{2, 0, 0, 0}))
	resp := regEnumResp(t, s, hive, ads.RegFlagEnumValueVTD, 0, `K`, 0x800)
	data := readData(t, resp)
	if len(data) != 1+1+4+4 { // name+NUL, type, data
		t.Fatalf("len = %d, want one value only", len(data))
	}
	if got := binary.LittleEndian.Uint32(data[6:10]); got != 2 {
		t.Errorf("value = %d, want 2 (replacement)", got)
	}
}

// TestRegistryDeleteKey checks the delete hives: an
// existing key removes with its subtree (code 0), a
// missing key reports code 1.
func TestRegistryDeleteKey(t *testing.T) {
	s := testServer(t)
	hive := ads.IGrpRegHKeyLocalMachine
	regWrite(t, s, hive, regValBuf(`Software\App`, "S", regDWORD, []byte{1, 0, 0, 0}))

	if code := regWrite(t, s, ads.IGrpRegDeleteLocalMachine, regKeyBuf(`Software\App`)); code != 0 {
		t.Errorf("delete existing: code = %d, want 0", code)
	}
	// The parent key survives but lost its child.
	resp := regEnumResp(t, s, hive, ads.RegFlagEnumKeys, 0, `Software`, 0x400)
	if code := u32At(resp, 0); code != ads.ErrDeviceNotFound.Code {
		t.Errorf("child after delete: code = 0x%04X, want 0x%04X",
			code, ads.ErrDeviceNotFound.Code)
	}
	// Deleting the same key again reports the tolerated 1.
	if code := regWrite(t, s, ads.IGrpRegDeleteLocalMachine, regKeyBuf(`Software\App`)); code != regInvalidKey {
		t.Errorf("delete missing: code = %d, want %d", code, regInvalidKey)
	}
	// Deleting a never-created key reports 1 as well.
	if code := regWrite(t, s, ads.IGrpRegDeleteLocalMachine, regKeyBuf(`Nope`)); code != regInvalidKey {
		t.Errorf("delete never-created: code = %d, want %d", code, regInvalidKey)
	}
}

// TestRegistryDeleteWholeSubtree checks that deleting a
// parent key removes its children and values too.
func TestRegistryDeleteWholeSubtree(t *testing.T) {
	s := testServer(t)
	hive := ads.IGrpRegHKeyLocalMachine
	regWrite(t, s, hive, regValBuf(`A\B\C`, "V", regDWORD, []byte{1, 0, 0, 0}))
	if code := regWrite(t, s, ads.IGrpRegDeleteLocalMachine, regKeyBuf(`A`)); code != 0 {
		t.Fatalf("delete: code = %d, want 0", code)
	}
	// The hive root is now empty: no children at all.
	resp := regEnumResp(t, s, hive, ads.RegFlagEnumKeys, 0, "", 0x400)
	if code := u32At(resp, 0); code != ads.ErrDeviceNotFound.Code {
		t.Errorf("root children after delete: code = 0x%04X, want 0x%04X",
			code, ads.ErrDeviceNotFound.Code)
	}
}

// TestRegistryBadBuffers rejects malformed import and
// enumerate buffers with ErrDeviceInvalidParam.
func TestRegistryBadBuffers(t *testing.T) {
	s := testServer(t)
	hive := ads.IGrpRegHKeyLocalMachine

	cases := []struct {
		name string
		data []byte
	}{
		{"no NUL at all", []byte("pathonly")},
		{"value too short", []byte("P\x00N\x00\x01\x02")},
		{"DWORD wrong length", regValBuf(`P`, "N", regDWORD, []byte{1, 2, 3})},
		{"unsupported type", regValBuf(`P`, "N", 99, nil)},
		{"REG_NONE with data", regValBuf(`P`, "N", regNone, []byte{1})},
	}
	for _, c := range cases {
		if code := regWrite(t, s, hive, c.data); code != ads.ErrDeviceInvalidParam.Code {
			t.Errorf("%s: code = 0x%04X, want 0x%04X",
				c.name, code, ads.ErrDeviceInvalidParam.Code)
		}
	}

	// Enumerate with a buffer that lacks the NUL.
	_, resp := call(t, s, ads.CmdReadWrite, rwPayload(hive, 0, 0x400, 'x', 'y'))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("enumerate no NUL: code = 0x%04X, want 0x%04X",
			code, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestRegistryHivesIndependent checks that the three hives
// keep separate key trees.
func TestRegistryHivesIndependent(t *testing.T) {
	s := testServer(t)
	regWrite(t, s, ads.IGrpRegHKeyLocalMachine,
		regValBuf(`Shared`, "V", regDWORD, []byte{1, 0, 0, 0}))
	// HKCU has no "Shared" key.
	resp := regEnumResp(t, s, ads.IGrpRegHKeyCurrentUser, ads.RegFlagEnumKeys, 0, "", 0x400)
	if code := u32At(resp, 0); code != ads.ErrDeviceNotFound.Code {
		t.Errorf("HKCU code = 0x%04X, want 0x%04X",
			code, ads.ErrDeviceNotFound.Code)
	}
	// HKLM does.
	resp = regEnumResp(t, s, ads.IGrpRegHKeyLocalMachine, ads.RegFlagEnumKeys, 0, "", 0x400)
	data := readData(t, resp)
	if string(data) != "Shared\x00" {
		t.Errorf("HKLM child = %q, want %q", data, "Shared\x00")
	}
}

// TestRegistryRootValues checks values stored at the hive
// root (empty key path) enumerate as root children.
func TestRegistryRootValues(t *testing.T) {
	s := testServer(t)
	hive := ads.IGrpRegHKeyClassesRoot
	if code := regWrite(t, s, hive, regValBuf("", "", regSZ, []byte("root\x00"))); code != 0 {
		t.Fatalf("root value: code = 0x%X", code)
	}
	resp := regEnumResp(t, s, hive, ads.RegFlagEnumValueVTD, 0, "", 0x800)
	data := readData(t, resp)
	if len(data) == 0 || data[0] != 0 {
		t.Errorf("default value name = % X, want empty", data[:min(len(data), 4)])
	}
}
