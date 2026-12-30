package server

import (
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// AddDataType registers a named PLC data type for the
// 0xF00E data type upload. The entry is deep-copied; Name
// must be set and unique.
func (t *SymbolTable) AddDataType(entry symbol.DataTypeEntry) error {
	if entry.Name == "" {
		return symError(ads.ErrDeviceInvalidParam.Code, "add data type: empty name")
	}
	if len(entry.Name) > 65535 { // name length is a u16 on the wire
		return symError(ads.ErrDeviceInvalidParam.Code, "add data type: name too long")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.types[entry.Name]; exists {
		return symError(ads.ErrDeviceExists.Code, "add data type "+strconv.Quote(entry.Name))
	}
	if t.types == nil {
		t.types = make(map[string]*symbol.DataTypeEntry)
	}
	stored := cloneDataTypeEntry(entry)
	t.types[entry.Name] = &stored
	t.typeOrder = append(t.typeOrder, &stored)
	return nil
}

// cloneDataTypeEntry deep-copies a type entry.
func cloneDataTypeEntry(e symbol.DataTypeEntry) symbol.DataTypeEntry {
	c := e
	if e.ArrayDim != nil {
		c.ArrayDim = append([]symbol.DataTypeArrayDim(nil), e.ArrayDim...)
	}
	if e.SubEntries != nil {
		c.SubEntries = make([]symbol.DataTypeEntry, len(e.SubEntries))
		for i, s := range e.SubEntries {
			c.SubEntries[i] = cloneDataTypeEntry(s)
		}
	}
	if e.Attributes != nil {
		c.Attributes = append([]symbol.DataTypeAttribute(nil), e.Attributes...)
	}
	if e.EnumValues != nil {
		c.EnumValues = make([]symbol.DataTypeEnumValue, len(e.EnumValues))
		for i, v := range e.EnumValues {
			c.EnumValues[i] = symbol.DataTypeEnumValue{
				Name:  v.Name,
				Value: append([]byte(nil), v.Value...),
			}
		}
	}
	return c
}

// TypesInfo returns the data type count and blob size.
func (t *SymbolTable) TypesInfo() (count, size uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	total := 0
	for _, e := range t.typeOrder {
		total += symbol.DataTypeEntrySize(*e)
	}
	return uint32(len(t.typeOrder)), uint32(total)
}

// UploadInfo2 returns the v3 upload-info fields: symbol
// count and blob size, then data type count and blob size.
func (t *SymbolTable) UploadInfo2() (symCount, symSize, dtCount, dtSize uint32) {
	symCount, symSize = t.UploadInfo()
	dtCount, dtSize = t.TypesInfo()
	return symCount, symSize, dtCount, dtSize
}

// TypesBlob builds the 0xF00E data type upload blob.
// The low 31 bits of iOffset select the first entry index
// (chunked resume); size caps the returned bytes. Entries
// pack greedily; the first entry that does not fit ends
// the chunk (C# TypeEntryMarshaler rule).
func (t *SymbolTable) TypesBlob(iOffset, size uint32) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.typesBlobLocked(iOffset, size)
}

// typesBlobLocked serves one chunk; hold t.mu.
func (t *SymbolTable) typesBlobLocked(iOffset, size uint32) []byte {
	start := int(iOffset & 0x7FFFFFFF)
	if start >= len(t.typeOrder) || size == 0 {
		return nil
	}
	// Exact size up front: no append growth.
	total := 0
	for i := start; i < len(t.typeOrder); i++ {
		n := symbol.DataTypeEntrySize(*t.typeOrder[i])
		if total+n > int(size) {
			break
		}
		total += n
		// Mirror the C# lookahead: stop once the room
		// left cannot hold a minimal entry anyway.
		if int(size)-total < symbol.DTMinMarshalSize {
			break
		}
	}
	blob := make([]byte, 0, total)
	off := 0
	for i := start; i < len(t.typeOrder) && off < total; i++ {
		next := symbol.AppendDataTypeEntry(nil, *t.typeOrder[i])
		blob = append(blob, next...)
		off += len(next)
	}
	return blob
}

// AddDataType registers a named PLC data type on the server.
func (s *Server) AddDataType(entry symbol.DataTypeEntry) error {
	return s.table.AddDataType(entry)
}
