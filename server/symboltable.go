package server

import (
	"fmt"
	"strconv"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Symbol is one entry of the server's symbol table.
// Value holds the little-endian wire bytes.
type Symbol struct {
	Name     string
	DataType uint32
	// TypeName is an optional user-defined PLC type
	// name; empty derives the wire name from DataType.
	TypeName string
	Value    []byte
	Writable bool
	Flags    uint32
	Handle   uint32
	// Attributes are the PLC attributes served with the
	// symbol (SymFlagAttributes section); nil when none.
	Attributes []ads.DataTypeAttribute
	// live, when set, backs Value with a Go value:
	// reads encode from it, writes decode into it.
	live *liveSym
}

// clone returns a deep copy of the symbol. Live bindings
// stay with the table; clones are byte snapshots.
func (s *Symbol) clone() *Symbol {
	c := *s
	c.Value = append(make([]byte, 0, len(s.Value)), s.Value...)
	if s.Attributes != nil {
		c.Attributes = make([]ads.DataTypeAttribute, len(s.Attributes))
		copy(c.Attributes, s.Attributes)
	}
	c.live = nil
	return &c
}

// SymbolTable is an in-memory symbol store.
// One mutex guards all state; methods return copies.
type SymbolTable struct {
	mu      sync.Mutex
	symbols map[string]*Symbol
	order   []*Symbol // insertion order; order[h-1].Handle == h
	// types is the named PLC data type registry served
	// via 0xF00E/0xF00F; typeOrder keeps wire order.
	types     map[string]*ads.DataTypeEntry
	typeOrder []*ads.DataTypeEntry
	// packMode is the struct layout AddStructSymbol
	// encodes with; guarded by mu, aligned (TC3 default)
	// unless SetPackMode changes it.
	packMode ads.StructLayout
}

// NewSymbolTable returns an empty table.
func NewSymbolTable() *SymbolTable {
	return &SymbolTable{symbols: make(map[string]*Symbol)}
}

// symError builds an *ads.Error with a protocol code.
func symError(code uint32, op string) error {
	return &ads.Error{Code: code, Op: op}
}

// Add registers a new symbol, rejecting duplicates.
// A []byte value is the raw wire image; anything else
// encodes via the data type. Fixed-size values must
// match their wire size.
func (t *SymbolTable) Add(name string, dataType uint32, value any, writable bool) (*Symbol, error) {
	return t.AddWithTypeName(name, dataType, "", value, writable)
}

// AddWithTypeName is Add plus an explicit type name.
// An empty name derives the wire name from dataType.
func (t *SymbolTable) AddWithTypeName(
	name string, dataType uint32, typeName string,
	value any, writable bool,
) (*Symbol, error) {
	if name == "" {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add symbol: empty name")
	}
	if len(name) > 65535 { // entry name length is a u16 on the wire
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add symbol: name too long")
	}
	image, err := wireValue(dataType, value)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"add symbol "+strconv.Quote(name)+": "+err.Error())
	}
	size, ok := typeSize(dataType)
	if !ok {
		size, ok = variableSize(dataType, len(image))
	}
	if !ok {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("add symbol %s: unsupported data type 0x%X", strconv.Quote(name), dataType))
	}
	if len(image) != size {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("add symbol %s: data type needs %d bytes, got %d", strconv.Quote(name), size, len(image)))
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
		TypeName: typeName,
		Value:    append(make([]byte, 0, len(image)), image...),
		Writable: writable,
		Flags:    flags,
		Handle:   uint32(len(t.order) + 1),
	}
	t.symbols[name] = s
	t.order = append(t.order, s)
	return s.clone(), nil
}

// Symbols returns a snapshot of the table by name.
// Values are deep copies.
func (t *SymbolTable) Symbols() map[string]Symbol {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]Symbol, len(t.symbols))
	for name, sym := range t.symbols {
		out[name] = *sym.clone()
	}
	return out
}

// Get returns a copy of the named symbol.
// Unknown names give ErrSymbolNotFound.
func (t *SymbolTable) Get(name string) (*Symbol, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, "get symbol "+strconv.Quote(name))
	}
	return s.clone(), nil
}

// SetAttributes replaces a symbol's PLC attribute list
// (served in the SymFlagAttributes upload section). An
// empty slice clears. Name and value are u8-length on the
// wire, so both must fit 255 bytes; the input is copied.
func (t *SymbolTable) SetAttributes(name string, attrs []ads.DataTypeAttribute) error {
	for _, a := range attrs {
		if len(a.Name) > 255 || len(a.Value) > 255 {
			return symError(ads.ErrDeviceInvalidParam.Code,
				"set attributes "+strconv.Quote(name)+": attribute name/value exceeds 255 bytes")
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return symError(ads.ErrSymbolNotFound.Code, "set attributes "+strconv.Quote(name))
	}
	if len(attrs) == 0 {
		s.Attributes = nil
		return nil
	}
	s.Attributes = make([]ads.DataTypeAttribute, len(attrs))
	copy(s.Attributes, attrs)
	return nil
}

// GetByHandle returns the symbol with this handle.
// Unknown handles give ErrSymbolNotFound.
func (t *SymbolTable) GetByHandle(h uint32) (*Symbol, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if h == 0 || int(h) > len(t.order) || t.order[h-1].Handle != h {
		return nil, symError(ads.ErrSymbolNotFound.Code, fmt.Sprintf("get handle %d", h))
	}
	return t.order[h-1].clone(), nil
}

// valueByHandle returns the live value for handle h.
// COW arrays are immutable; callers must not write.
func (t *SymbolTable) valueByHandle(h uint32) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, err := t.lookupHandle(h)
	if err != nil {
		return nil, err
	}
	return s.readValue()
}

// valueByName returns the live value for name.
// COW arrays are immutable; callers must not write.
func (t *SymbolTable) valueByName(name string) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, "get symbol "+strconv.Quote(name))
	}
	return s.readValue()
}

// lookupHandle resolves handle h to its symbol.
// Caller holds t.mu; unknown h gives not-found.
func (t *SymbolTable) lookupHandle(h uint32) (*Symbol, error) {
	if h == 0 || int(h) > len(t.order) || t.order[h-1].Handle != h {
		return nil, symError(ads.ErrSymbolNotFound.Code, fmt.Sprintf("get handle %d", h))
	}
	return t.order[h-1], nil
}

// Release validates a handle; it is not recycled.
// The symbol stays reachable by name and handle.
func (t *SymbolTable) Release(h uint32) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if h == 0 || int(h) > len(t.order) || t.order[h-1].Handle != h {
		return symError(ads.ErrSymbolNotFound.Code, fmt.Sprintf("release handle %d", h))
	}
	return nil
}

// Len returns the number of symbols.
func (t *SymbolTable) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.order)
}

// UploadInfo returns the symbol count and blob size.
func (t *SymbolTable) UploadInfo() (count, size uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return uint32(len(t.order)), uint32(len(t.blobLocked()))
}

// UploadBlob builds the SYM_UPLOAD blob.
// Entries appear in insertion order.
func (t *SymbolTable) UploadBlob() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.blobLocked(), nil
}

// InfoByName returns one symbol's info entry blob.
func (t *SymbolTable) InfoByName(name string) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, "info symbol "+strconv.Quote(name))
	}
	return encodeSymbolEntry(s), nil
}

// Download registers the symbols of a download blob.
// The wire carries definitions, not values.
func (t *SymbolTable) Download(blob []byte) error {
	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		return symError(ads.ErrDeviceInvalidParam.Code, "download symbol: "+err.Error())
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// Validate all entries first: a bad blob is
	// a no-op, not a partial registration.
	for _, e := range entries {
		if s, ok := t.symbols[e.Name]; ok && s.live != nil {
			return symError(ads.ErrDeviceInvalidParam.Code,
				"download symbol: "+strconv.Quote(e.Name)+" is live-bound; "+
					"redeclaring it would orphan its Go value")
		}
		if e.Name == "" {
			return symError(ads.ErrDeviceInvalidParam.Code, "download symbol: empty name")
		}
		size, ok := typeSize(e.DataType)
		if !ok {
			size, ok = variableSize(e.DataType, int(e.Size))
		}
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
			// Update in place: the handle is stable.
			s.DataType = e.DataType
			s.TypeName = e.Type
			s.Writable = writable
			s.Flags = flags
			s.Attributes = e.Attributes
			if len(s.Value) != int(e.Size) {
				s.Value = make([]byte, e.Size)
			}
			continue
		}
		s := &Symbol{
			Name:       e.Name,
			DataType:   e.DataType,
			TypeName:   e.Type,
			Value:      make([]byte, e.Size),
			Writable:   writable,
			Flags:      flags,
			Handle:     uint32(len(t.order) + 1),
			Attributes: e.Attributes,
		}
		t.symbols[e.Name] = s
		t.order = append(t.order, s)
	}
	return nil
}

// blobLocked builds the upload blob; hold t.mu. The
// blob is sized exactly up front: no append growth.
func (t *SymbolTable) blobLocked() []byte {
	total := 0
	for _, s := range t.order {
		total += ads.SymbolEntrySize(s.entry())
	}
	blob := make([]byte, 0, total)
	for _, s := range t.order {
		blob = ads.AppendSymbolEntry(blob, s.entry())
	}
	return blob
}

// entry returns the wire SymbolEntry for s. The value
// path is IGrpSymValByHnd + handle.
func (s *Symbol) entry() ads.SymbolEntry {
	return ads.SymbolEntry{
		IGroup:     ads.IGrpSymValByHnd,
		IOffset:    s.Handle,
		Size:       uint32(len(s.Value)),
		DataType:   s.DataType,
		Flags:      s.Flags,
		Name:       s.Name,
		Type:       s.typeName(),
		Attributes: s.Attributes,
	}
}

// encodeSymbolEntry builds one blob symbol entry.
func encodeSymbolEntry(s *Symbol) []byte {
	return ads.EncodeSymbolEntry(s.entry())
}

// typeName returns the wire type name.
// TypeName wins; else derive from the data type.
func (s *Symbol) typeName() string {
	if s.TypeName != "" {
		return s.TypeName
	}
	return ads.DataTypeName(s.DataType)
}

// typeSize returns the fixed wire size of a type.
// Variable-size types and VOID report false.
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

// variableSize checks a variable-size type's size.
// The buffer length IS the symbol's wire size.
func variableSize(dataType uint32, size int) (int, bool) {
	switch dataType {
	case ads.DTString:
		if size < 1 {
			return 0, false
		}
		return size, true
	case ads.DTWString:
		if size < 2 || size%2 != 0 {
			return 0, false
		}
		return size, true
	case ads.DTBigType:
		return size, true
	}
	return 0, false
}
