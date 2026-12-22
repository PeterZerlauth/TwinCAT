package server

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Symbol is one entry of the server's symbol table. Value holds the
// little-endian wire bytes; its length is fixed by DataType (v1 types all
// have a fixed size — see typeSize). Flags carries the ADS symbol flags;
// bit 5 (ads.SymFlagReadOnly) is set exactly when Writable is false.
// Handle is the 1-based insertion index, assigned at Add time and never
// reused (roadmap S2: stable handles, no free list).
type Symbol struct {
	Name     string
	DataType uint32
	Value    []byte
	Writable bool
	Flags    uint32
	Handle   uint32
}

// clone returns a deep copy, so callers can never mutate table state
// through a returned symbol.
func (s *Symbol) clone() *Symbol {
	c := *s
	c.Value = append(make([]byte, 0, len(s.Value)), s.Value...)
	return &c
}

// SymbolTable is an in-memory symbol store: name → symbol, with insertion
// order defining the stable handles. One mutex guards all state; every
// method locks internally and returns copies, so handlers never touch the
// mutex directly (roadmap "Concurrency model").
type SymbolTable struct {
	mu      sync.Mutex
	symbols map[string]*Symbol
	order   []*Symbol // insertion order; order[h-1].Handle == h
}

// NewSymbolTable returns an empty table.
func NewSymbolTable() *SymbolTable {
	return &SymbolTable{symbols: make(map[string]*Symbol)}
}

// symError builds an *ads.Error carrying a protocol error code, so the
// frame handler can lift the code straight into the response's Result.
// errors.Is matches by code regardless of Op.
func symError(code uint32, op string) error {
	return &ads.Error{Code: code, Op: op}
}

// Add registers a new symbol. The value length must match the data type's
// fixed wire size; v1 accepts the integer/real/bool codes only — STRING,
// WSTRING, BIGTYPE and VOID are rejected (roadmap S2: wire semantics for
// those need a design pass). Duplicate names are rejected. The returned
// symbol is a copy.
func (t *SymbolTable) Add(name string, dataType uint32, value []byte, writable bool) (*Symbol, error) {
	if name == "" {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add symbol: empty name")
	}
	if len(name) > 65535 { // entry name length is a u16 on the wire
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add symbol: name too long")
	}
	size, ok := typeSize(dataType)
	if !ok {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("add symbol %s: unsupported data type 0x%X", strconv.Quote(name), dataType))
	}
	if len(value) != size {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("add symbol %s: data type needs %d bytes, got %d", strconv.Quote(name), size, len(value)))
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.symbols[name]; exists {
		return nil, symError(ads.ErrDeviceExists.Code, "add symbol "+strconv.Quote(name))
	}
	flags := uint32(0)
	if !writable {
		flags |= ads.SymFlagReadOnly
	}
	s := &Symbol{
		Name:     name,
		DataType: dataType,
		Value:    append(make([]byte, 0, len(value)), value...),
		Writable: writable,
		Flags:    flags,
		Handle:   uint32(len(t.order) + 1),
	}
	t.symbols[name] = s
	t.order = append(t.order, s)
	return s.clone(), nil
}

// Symbols returns a snapshot of the table keyed by symbol name. The values
// are deep copies — mutating them (or the map) never touches table state.
func (t *SymbolTable) Symbols() map[string]Symbol {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]Symbol, len(t.symbols))
	for name, sym := range t.symbols {
		out[name] = *sym.clone()
	}
	return out
}

// Get returns a copy of the symbol stored under name, or an
// *ads.Error(ErrSymbolNotFound).
func (t *SymbolTable) Get(name string) (*Symbol, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, "get symbol "+strconv.Quote(name))
	}
	return s.clone(), nil
}

// GetByHandle returns a copy of the symbol with the given handle, or an
// *ads.Error(ErrSymbolNotFound).
func (t *SymbolTable) GetByHandle(h uint32) (*Symbol, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if h == 0 || int(h) > len(t.order) || t.order[h-1].Handle != h {
		return nil, symError(ads.ErrSymbolNotFound.Code, fmt.Sprintf("get handle %d", h))
	}
	return t.order[h-1].clone(), nil
}

// Release releases a handle. Real TwinCAT invalidates the handle and
// recycles it; here handles are stable (roadmap S2 decision), so Release
// only validates the handle — the symbol stays reachable by name and by
// handle. Unknown handles return *ads.Error(ErrSymbolNotFound).
func (t *SymbolTable) Release(h uint32) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if h == 0 || int(h) > len(t.order) || t.order[h-1].Handle != h {
		return symError(ads.ErrSymbolNotFound.Code, fmt.Sprintf("release handle %d", h))
	}
	return nil
}

// Set writes value to the named symbol, discarding the pre-write value.
// It is a thin wrapper over SetWithOld so the READONLY and size rules live
// in exactly one place (S-H4): a write to a read-only symbol returns
// *ads.Error(ErrAccessDenied), a length mismatch *ads.Error(ErrDeviceInvalidParam),
// and an unknown symbol *ads.Error(ErrSymbolNotFound). Partial writes are
// not a v1 concept — the length must match the symbol's value size exactly.
func (t *SymbolTable) Set(name string, value []byte) error {
	_, err := t.SetWithOld(name, value)
	return err
}

// SetWithOld writes value to the named symbol and returns the symbol's
// pre-write value, both under one lock hold — the atomic old/new capture
// the ONCHA notification trigger needs (a write that does not change the
// value does not notify). The post-write value is value itself: Set
// validates the length, so the written bytes are exactly the stored bytes.
// This is the canonical write path: READONLY returns
// *ads.Error(ErrAccessDenied), a length mismatch
// *ads.Error(ErrDeviceInvalidParam), an unknown symbol
// *ads.Error(ErrSymbolNotFound); Set delegates here (S-H4).
func (t *SymbolTable) SetWithOld(name string, value []byte) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, "set symbol "+strconv.Quote(name))
	}
	if !s.Writable {
		return nil, symError(ads.ErrAccessDenied.Code, "set read-only symbol "+strconv.Quote(name))
	}
	if len(value) != len(s.Value) {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("set symbol %s: needs %d bytes, got %d", strconv.Quote(name), len(s.Value), len(value)))
	}
	old := append(make([]byte, 0, len(s.Value)), s.Value...)
	copy(s.Value, value)
	return old, nil
}

// ReadWrite atomically applies value to the named symbol and returns the
// symbol's post-write value: the write lands before the read within one
// lock hold, which is what ADS CMD_READ_WRITE (0x09) is for. The
// write-then-read ordering follows Beckhoff's description of the service;
// the vendored C++ reference does not implement 0x09, so re-confirm it
// when a 0x09 interop test exists. READONLY and size rules apply as in
// SetWithOld.
func (t *SymbolTable) ReadWrite(name string, value []byte) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, "read/write symbol "+strconv.Quote(name))
	}
	if !s.Writable {
		return nil, symError(ads.ErrAccessDenied.Code, "read/write read-only symbol "+strconv.Quote(name))
	}
	if len(value) != len(s.Value) {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("read/write symbol %s: needs %d bytes, got %d", strconv.Quote(name), len(s.Value), len(value)))
	}
	copy(s.Value, value)
	return append(make([]byte, 0, len(s.Value)), s.Value...), nil
}

// Len returns the number of symbols.
func (t *SymbolTable) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.order)
}

// UploadInfo returns the symbol count and the total blob size, the two
// u32s of SYM_UPLOADINFO (IGrpSymUploadInfo, 0xF00C).
func (t *SymbolTable) UploadInfo() (count, size uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return uint32(len(t.order)), uint32(len(t.blobLocked()))
}

// UploadBlob builds the SYM_UPLOAD blob (IGrpSymUpload, 0xF00B): the
// entries of every symbol in insertion order. It currently cannot fail
// (Add validates everything the blob needs); the error is kept for
// symmetry with InfoByName and future type support.
func (t *SymbolTable) UploadBlob() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.blobLocked(), nil
}

// InfoByName returns the SYM_INFOBYNAMEEX entry blob (IGrpSymInfoByNameEx,
// 0xF009) for one symbol — the same encoding as in the upload blob.
func (t *SymbolTable) InfoByName(name string) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, "info symbol "+strconv.Quote(name))
	}
	return encodeSymbolEntry(s), nil
}

// Download registers the symbols of a download blob (IGrpSymDownload,
// 0xF00A — a blob of AdsSymbolEntry structs, the same encoding the upload
// blob (0xF00B) uses). The wire carries definitions, not values: each new
// symbol starts zero-initialized at its declared size. A name that already
// exists is updated in place — the handle stays stable (roadmap S2: no
// invalidation on re-registration) and the current value survives while
// the size is unchanged — so downloading the same blob twice is
// idempotent. The bit 5 (SymFlagReadOnly) of an entry's flags decides
// writability, normalized to the Symbol.Flags invariant. The blob applies
// atomically: when any entry is invalid (empty name, unsupported data
// type, size/type mismatch) nothing is registered.
func (t *SymbolTable) Download(blob []byte) error {
	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		return symError(ads.ErrDeviceInvalidParam.Code, "download symbol: "+err.Error())
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// Validate every entry before mutating anything, so a bad blob is a
	// no-op rather than a partial registration.
	for _, e := range entries {
		if e.Name == "" {
			return symError(ads.ErrDeviceInvalidParam.Code, "download symbol: empty name")
		}
		size, ok := typeSize(e.DataType)
		if !ok {
			return symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("download symbol %s: unsupported data type 0x%X", strconv.Quote(e.Name), e.DataType))
		}
		if int(e.Size) != size {
			return symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("download symbol %s: entry size %d does not match data type 0x%X (%d bytes)",
					strconv.Quote(e.Name), e.Size, e.DataType, size))
		}
	}
	for _, e := range entries {
		writable := e.Flags&ads.SymFlagReadOnly == 0
		flags := uint32(0)
		if !writable {
			flags |= ads.SymFlagReadOnly
		}
		if s, ok := t.symbols[e.Name]; ok {
			// Update in place: the handle is stable; the value survives
			// while the size does not change.
			s.DataType = e.DataType
			s.Writable = writable
			s.Flags = flags
			if len(s.Value) != int(e.Size) {
				s.Value = make([]byte, e.Size)
			}
			continue
		}
		s := &Symbol{
			Name:     e.Name,
			DataType: e.DataType,
			Value:    make([]byte, e.Size),
			Writable: writable,
			Flags:    flags,
			Handle:   uint32(len(t.order) + 1),
		}
		t.symbols[e.Name] = s
		t.order = append(t.order, s)
	}
	return nil
}

// blobLocked builds the full upload blob. Callers must hold t.mu.
func (t *SymbolTable) blobLocked() []byte {
	var blob []byte
	for _, s := range t.order {
		blob = append(blob, encodeSymbolEntry(s)...)
	}
	return blob
}

// entryHeaderSize is the AdsSymbolEntry header: 6 x u32 + 3 x u16
// (standalone/AdsDef.h:462; mirrored by ads.parseSymbolEntry).
const entryHeaderSize = 30

// encodeSymbolEntry builds one symbol entry: the 30-byte header followed
// by three NUL-terminated strings (name, type, comment); the declared u16
// lengths exclude the NUL. IGroup/IOffset announce the value access path
// (IGrpSymValByHnd + handle) — the runtime value handler must accept
// exactly that pair (roadmap S2: functional self-consistency). The type
// string is the PLC type name from the ADSDATATYPEID table.
func encodeSymbolEntry(s *Symbol) []byte {
	name := []byte(s.Name)
	typ := []byte(dataTypeName(s.DataType))
	body := len(name) + 1 + len(typ) + 1 + 1 // comment is always empty in v1
	b := make([]byte, entryHeaderSize+body)
	binary.LittleEndian.PutUint32(b[0:4], uint32(entryHeaderSize+body)) // EntryLength
	binary.LittleEndian.PutUint32(b[4:8], ads.IGrpSymValByHnd)          // IGroup
	binary.LittleEndian.PutUint32(b[8:12], s.Handle)                    // IOffset
	binary.LittleEndian.PutUint32(b[12:16], uint32(len(s.Value)))       // Size
	binary.LittleEndian.PutUint32(b[16:20], s.DataType)
	binary.LittleEndian.PutUint32(b[20:24], s.Flags)
	binary.LittleEndian.PutUint16(b[24:26], uint16(len(name)))
	binary.LittleEndian.PutUint16(b[26:28], uint16(len(typ)))
	binary.LittleEndian.PutUint16(b[28:30], 0) // comment length
	off := entryHeaderSize
	off = putNulString(b, off, name)
	off = putNulString(b, off, typ)
	off = putNulString(b, off, nil) // empty comment: just the NUL
	return b
}

// putNulString copies s plus a terminating NUL into b at off and returns
// the new offset.
func putNulString(b []byte, off int, s []byte) int {
	copy(b[off:], s)
	b[off+len(s)] = 0
	return off + len(s) + 1
}

// typeSize returns the fixed wire size of a v1 data type. STRING, WSTRING,
// BIGTYPE and VOID have no fixed size and are rejected by Add.
func typeSize(dataType uint32) (int, bool) {
	switch dataType {
	case ads.DTBool, ads.DTSInt, ads.DTByte:
		return 1, true
	case ads.DTInt, ads.DTWord:
		return 2, true
	case ads.DTDInt, ads.DTReal, ads.DTDWord:
		return 4, true
	case ads.DTLInt, ads.DTLWord, ads.DTLReal:
		return 8, true
	default:
		return 0, false
	}
}

// dataTypeName maps a v1 data type code to its PLC type name (the PLC type
// column of the official ADSDATATYPEID table), used as the symbol entry's
// type string in upload blobs.
func dataTypeName(dataType uint32) string {
	switch dataType {
	case ads.DTBool:
		return "BOOL"
	case ads.DTSInt:
		return "SINT"
	case ads.DTByte:
		return "BYTE"
	case ads.DTInt:
		return "INT"
	case ads.DTWord:
		return "WORD"
	case ads.DTDInt:
		return "DINT"
	case ads.DTReal:
		return "REAL"
	case ads.DTDWord:
		return "DWORD"
	case ads.DTLInt:
		return "LINT"
	case ads.DTLWord:
		return "LWORD"
	case ads.DTLReal:
		return "LREAL"
	}
	return ""
}
