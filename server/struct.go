package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Typed struct support (phase 3, user priority 2026-12-23). Real TwinCAT
// reports STRUCT symbols as BIGTYPE (0x41) whose value is the struct's packed
// little-endian memory image; AdsLib additionally reaches single members
// through flattened name.field symbols. AddStructSymbol registers the
// whole-struct form: every field (ads.StructField) carries its own value, and
// the fields are encoded with ads.EncodeStructValue into the packed wire
// image (declaration order) stored under DTBigType — from the wire's point of
// view a struct symbol is an ordinary BIGTYPE symbol, readable, writable and
// notifiable like any other.
//
// The field layout (ads.StructField) may mix fixed-size types and
// STRING/WSTRING (the latter with a buffer Size); BIGTYPE/VOID (nested
// structs/arrays) fields are future work. Single-member access stays available
// by adding flattened name.field symbols with Add.

// AddStructSymbol registers a PLC struct as one BIGTYPE symbol: the fields
// (declared with ads.Field / ads.StringField / ads.WStringField, each carrying
// its value) are encoded into the packed wire image with ads.EncodeStructValue
// and stored under dataType DTBigType. A field with no fixed wire size (BIGTYPE,
// VOID, unknown) fails with ErrDeviceInvalidParam; Add's errors (empty or
// duplicate name) are returned unchanged. The returned *Symbol carries the image.
func (t *SymbolTable) AddStructSymbol(name string, fields []ads.StructField, writable bool) (*Symbol, error) {
	image, err := ads.EncodeStructValue(fields, ads.FieldValues(fields))
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add struct symbol: "+err.Error())
	}
	return t.Add(name, ads.DTBigType, image, writable)
}

// AddStructSymbol adds a writable struct symbol — the convenience entry point
// for server owners (cmd/adsserver's sample table, tests). Declare the fields
// with ads.Field / ads.StringField / ads.WStringField, each carrying its value:
//
//	s.AddStructSymbol("MAIN.player",
//		ads.Field("Health", ads.DTDInt, int32(100)),
//		ads.StringField("Name", 32, "hero"),
//		ads.Field("Speed", ads.DTReal, float32(3.5)))
//
// AddStructSymbol's errors (a field with no fixed wire size) and Add's errors
// (empty or duplicate name) are returned unchanged.
func (s *Server) AddStructSymbol(name string, fields ...ads.StructField) error {
	_, err := s.table.AddStructSymbol(name, fields, true)
	return err
}

// AddReadOnlyStructSymbol adds a read-only struct symbol (writes rejected with
// ACCESS_DENIED, like a const PLC struct). Same field declarations and errors
// as AddStructSymbol.
func (s *Server) AddReadOnlyStructSymbol(name string, fields ...ads.StructField) error {
	_, err := s.table.AddStructSymbol(name, fields, false)
	return err
}
