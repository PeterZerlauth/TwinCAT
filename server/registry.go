package server

import (
	"bytes"
	"encoding/binary"
	"sort"
	"strings"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Registry value types (wrap_registry.h).
const (
	regNone     uint32 = 0
	regSZ       uint32 = 1
	regExpandSZ uint32 = 2
	regBinary   uint32 = 3
	regDWORD    uint32 = 4
	regMultiSZ  uint32 = 7
	regQWORD    uint32 = 11
)

// regInvalidKey is SYSTEMSERVICE_REGISTRY_INVALIDKEY;
// the import client tolerates it for missing keys.
const regInvalidKey = 1

// regValue is one registry value: name, type and data.
type regValue struct {
	name  string
	vtype uint32
	data  []byte
}

// regKey is one registry key: its values and child keys.
// Enumeration order is by name (documented simplification).
type regKey struct {
	values   []regValue
	children map[string]*regKey
}

// registryStore is the synthetic in-memory registry.
// It starts empty; paths are case-sensitive (documented
// simplification vs. the Windows registry).
type registryStore struct {
	mu    sync.Mutex
	roots map[uint32]*regKey // hive → root key
}

// newRegistryStore returns an empty registry store.
func newRegistryStore() *registryStore {
	return &registryStore{roots: make(map[uint32]*regKey)}
}

// keyLocked returns the key at path within the hive, or
// nil when any part is missing. Caller holds mu.
func (st *registryStore) keyLocked(hive uint32, path string) *regKey {
	k, ok := st.roots[hive]
	if !ok {
		return nil
	}
	if path == "" {
		return k
	}
	for _, part := range strings.Split(path, "\\") {
		if part == "" {
			return nil
		}
		k = k.children[part]
		if k == nil {
			return nil
		}
	}
	return k
}

// ensureKeyLocked creates path and its parents under the
// hive, returning the leaf key. Caller holds mu.
func (st *registryStore) ensureKeyLocked(hive uint32, path string) (*regKey, error) {
	k, ok := st.roots[hive]
	if !ok {
		k = &regKey{children: make(map[string]*regKey)}
		st.roots[hive] = k
	}
	if path == "" {
		return k, nil
	}
	for _, part := range strings.Split(path, "\\") {
		if part == "" {
			return nil, symError(ads.ErrDeviceInvalidParam.Code,
				"registry: empty path part")
		}
		child, ok := k.children[part]
		if !ok {
			child = &regKey{children: make(map[string]*regKey)}
			k.children[part] = child
		}
		k = child
	}
	return k, nil
}

// deleteKeyLocked removes path and its subtree from the
// hive; false when the key does not exist. Caller holds mu.
func (st *registryStore) deleteKeyLocked(hive uint32, path string) bool {
	if path == "" {
		delete(st.roots, hive)
		return true
	}
	parts := strings.Split(path, "\\")
	k, ok := st.roots[hive]
	if !ok {
		return false
	}
	for _, part := range parts[:len(parts)-1] {
		k, ok = k.children[part]
		if !ok {
			return false
		}
	}
	last := parts[len(parts)-1]
	if _, ok := k.children[last]; !ok {
		return false
	}
	delete(k.children, last)
	return true
}

// registryEnumerate serves one enumeration step of a
// key's values (VTD flag) or child keys (zero flag).
// The key path rides NUL-terminated in the write data;
// the index is the offset's low 30 bits.
func (st *registryStore) registryEnumerate(req ads.ReadWriteRequest) ([]byte, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	path, err := regBufferPath(req.WriteData)
	if err != nil {
		return nil, err
	}
	k := st.keyLocked(req.IGroup, path)
	if k == nil {
		return nil, symError(ads.ErrDeviceNotFound.Code,
			"registry: key not found")
	}
	index := int(req.IOffset & ^ads.RegFlagEnumValueMask)
	if req.IOffset&ads.RegFlagEnumValueMask == ads.RegFlagEnumValueVTD {
		return st.valueAtLocked(k, index, int(req.ReadSize))
	}
	name := st.childAtLocked(k, index, int(req.ReadSize))
	if name == nil {
		return nil, symError(ads.ErrDeviceNotFound.Code,
			"registry: child index out of range")
	}
	return name, nil
}

// valueAtLocked returns the index-th value as
// name NUL + type u32 + data. Caller holds mu.
func (st *registryStore) valueAtLocked(k *regKey, index, readSize int) ([]byte, error) {
	values := make([]regValue, len(k.values))
	copy(values, k.values)
	sort.Slice(values, func(i, j int) bool { return values[i].name < values[j].name })
	if index >= len(values) {
		return nil, symError(ads.ErrDeviceNotFound.Code,
			"registry: value index out of range")
	}
	v := &values[index]
	out := make([]byte, 0, len(v.name)+1+4+len(v.data))
	out = append(out, v.name...)
	out = append(out, 0)
	var tb [4]byte
	binary.LittleEndian.PutUint32(tb[:], v.vtype)
	out = append(out, tb[:]...)
	out = append(out, v.data...)
	if len(out) > readSize {
		out = out[:readSize]
	}
	return out, nil
}

// childAtLocked returns the index-th child key name as
// a NUL-terminated string. Caller holds mu.
func (st *registryStore) childAtLocked(k *regKey, index, readSize int) []byte {
	names := make([]string, 0, len(k.children))
	for name := range k.children {
		names = append(names, name)
	}
	sort.Strings(names)
	if index >= len(names) {
		return nil // caller maps nil to DEVICE_NOT_FOUND
	}
	return nulString(names[index], readSize)
}

// registryWrite stores one imported value: the buffer is
// path NUL + name NUL + type u32LE + data. Missing
// parent keys are created. Caller path comes from the
// import's current key entry.
func (st *registryStore) registryWrite(hive uint32, data []byte) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	path, rest, err := regSplitNul(data)
	if err != nil {
		return err
	}
	name, rest, err := regSplitNul(rest)
	if err != nil {
		return err
	}
	if len(rest) < 4 {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"registry: value too short")
	}
	vtype := binary.LittleEndian.Uint32(rest[0:4])
	if err := verifyRegType(vtype, len(rest)-4); err != nil {
		return err
	}
	vdata := make([]byte, len(rest)-4)
	copy(vdata, rest[4:])
	k, err := st.ensureKeyLocked(hive, path)
	if err != nil {
		return err
	}
	for i := range k.values {
		if k.values[i].name == name {
			k.values[i] = regValue{name: name, vtype: vtype, data: vdata}
			return nil
		}
	}
	k.values = append(k.values, regValue{name: name, vtype: vtype, data: vdata})
	return nil
}

// registryDelete removes the key named by a delete-hive
// write. A missing key reports code 1, which the import
// client tolerates (it wanted the key gone anyway).
func (st *registryStore) registryDelete(hive uint32, data []byte) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	path, err := regBufferPath(data)
	if err != nil {
		return err
	}
	base, ok := deleteHiveBase(hive)
	if !ok {
		return symError(ads.ErrInvalidGroup.Code, "registry: delete hive")
	}
	if !st.deleteKeyLocked(base, path) {
		return symError(regInvalidKey, "registry: key not found")
	}
	return nil
}

// deleteHiveBase maps a delete hive to its base hive.
func deleteHiveBase(hive uint32) (uint32, bool) {
	switch hive {
	case ads.IGrpRegDeleteLocalMachine:
		return ads.IGrpRegHKeyLocalMachine, true
	case ads.IGrpRegDeleteCurrentUser:
		return ads.IGrpRegHKeyCurrentUser, true
	case ads.IGrpRegDeleteClassesRoot:
		return ads.IGrpRegHKeyClassesRoot, true
	default:
		return 0, false
	}
}

// regBufferPath returns the NUL-terminated path from a
// registry buffer, ignoring any bytes after the NUL.
func regBufferPath(buf []byte) (string, error) {
	i := bytes.IndexByte(buf, 0)
	if i < 0 {
		return "", symError(ads.ErrDeviceInvalidParam.Code,
			"registry: missing NUL terminator")
	}
	return string(buf[:i]), nil
}

// regSplitNul splits buf at its first NUL byte,
// returning the head and the bytes after the NUL.
func regSplitNul(buf []byte) (string, []byte, error) {
	i := bytes.IndexByte(buf, 0)
	if i < 0 {
		return "", nil, symError(ads.ErrDeviceInvalidParam.Code,
			"registry: missing NUL terminator")
	}
	return string(buf[:i]), buf[i+1:], nil
}

// verifyRegType enforces the data-length rules the
// client applies in VerifyDataLen (RegistryAccess.cpp).
func verifyRegType(vtype uint32, dataLen int) error {
	switch vtype {
	case regNone:
		if dataLen != 0 {
			return symError(ads.ErrDeviceInvalidParam.Code,
				"registry: REG_NONE with data")
		}
	case regSZ, regExpandSZ, regBinary, regMultiSZ:
		// Any length accepted, as by the client.
	case regDWORD:
		if dataLen != 4 {
			return symError(ads.ErrDeviceInvalidParam.Code,
				"registry: REG_DWORD needs 4 data bytes")
		}
	case regQWORD:
		if dataLen != 8 {
			return symError(ads.ErrDeviceInvalidParam.Code,
				"registry: REG_QWORD needs 8 data bytes")
		}
	default:
		return symError(ads.ErrDeviceInvalidParam.Code,
			"registry: unsupported value type")
	}
	return nil
}

// nulString NUL-terminates s within a size-bounded
// buffer, truncating s when it does not fit.
func nulString(s string, size int) []byte {
	if size <= 0 {
		return nil
	}
	if len(s) > size-1 {
		s = s[:size-1]
	}
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}
