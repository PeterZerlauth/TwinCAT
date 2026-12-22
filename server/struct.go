package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Typed struct support (phase 3, user priority 2026-12-23). Real TwinCAT
// reports STRUCT symbols as BIGTYPE (0x41) whose value is the struct's packed
// little-endian memory image; AdsLib additionally reaches single members
// through flattened name.field symbols. AddStructSymbol registers the
// whole-struct form: values are encoded with ads.EncodeStructValue (one field
// per value, in declaration order, packed layout) and stored under
// DTBigType — from the wire's point of view a struct symbol is an ordinary
// BIGTYPE symbol, readable, writable and notifiable like any other.
//
// The field layout (ads.StructField) may mix fixed-size types and
// STRING/WSTRING (the latter with a buffer Size); BIGTYPE/VOID (nested
// structs/arrays) fields are future work. Single-member access stays available
// by adding flattened name.field symbols with Add.

// AddStructSymbol registers a PLC struct as one BIGTYPE symbol: values (the
// native Go types of the field data types, one per field, see
// ads.EncodeStructValue) are encoded into the packed wire image and stored
// under dataType DTBigType. A field with no fixed wire size (BIGTYPE, VOID,
// unknown) or a field/value count mismatch fails with ErrDeviceInvalidParam;
// Add's errors (empty or duplicate name) are returned unchanged. The returned
// *Symbol carries the image.
func (t *SymbolTable) AddStructSymbol(name string, fields []ads.StructField, values []any, writable bool) (*Symbol, error) {
	image, err := ads.EncodeStructValue(fields, values)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add struct symbol: "+err.Error())
	}
	return t.Add(name, ads.DTBigType, image, writable)
}

// AddStructSymbol adds a writable struct symbol — the convenience entry point
// for server owners (cmd/adsserver's sample table, tests):
// Table().AddStructSymbol with writable set. AddStructSymbol's errors
// (field with no fixed wire size, field/value mismatch) and Add's errors
// (empty or duplicate name) are returned unchanged.
func (s *Server) AddStructSymbol(name string, fields []ads.StructField, values []any) error {
	_, err := s.table.AddStructSymbol(name, fields, values, true)
	return err
}

// AddReadOnlyStructSymbol adds a read-only struct symbol (writes rejected with
// ACCESS_DENIED, like a const PLC struct). Same errors as AddStructSymbol.
func (s *Server) AddReadOnlyStructSymbol(name string, fields []ads.StructField, values []any) error {
	_, err := s.table.AddStructSymbol(name, fields, values, false)
	return err
}
