package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Typed array support (phase 3, user priority 2026-12-23). Real TwinCAT
// reports ARRAY symbols as BIGTYPE (0x41) whose value is a contiguous
// little-endian image of the fixed-size elements; AdsLib additionally
// reaches single elements through flattened name[i] symbols
// (third_party/ADS/example/example.cpp). AddArraySymbol registers the
// whole-array form: values are encoded with ads.EncodeArrayValue (one
// fixed-size element per value, in order) and stored under DTBigType —
// from the wire's point of view an array symbol is an ordinary BIGTYPE
// symbol, readable, writable and notifiable like any other.
//
// Only fixed-size element types are supported (ads.ArrayElemSize); arrays
// of STRING/WSTRING/BIGTYPE are future work. Single-element access stays
// available by adding flattened name[i] symbols with Add.

// AddArraySymbol registers a fixed-size PLC array as one BIGTYPE symbol:
// values (the native Go types of the element data type, see
// ads.EncodeArrayValue) are encoded into the contiguous wire image and
// stored under dataType DTBigType. A variable-size or unknown element type
// fails with ErrDeviceInvalidParam; Add's errors (empty or duplicate name)
// are returned unchanged. The returned *Symbol carries the image.
func (t *SymbolTable) AddArraySymbol(name string, dataType uint32, values []any, writable bool) (*Symbol, error) {
	image, err := ads.EncodeArrayValue(dataType, values)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add array symbol: "+err.Error())
	}
	return t.Add(name, ads.DTBigType, image, writable)
}

// AddArraySymbol adds a writable fixed-size array symbol — the convenience
// entry point for server owners (cmd/adsserver's sample table, tests):
// Table().AddArraySymbol with writable set. AddArraySymbol's errors
// (variable-size element type) and Add's errors (empty or duplicate name,
// wrong image) are returned unchanged.
func (s *Server) AddArraySymbol(name string, dataType uint32, values []any) error {
	_, err := s.table.AddArraySymbol(name, dataType, values, true)
	return err
}

// AddReadOnlyArraySymbol adds a read-only fixed-size array symbol (writes
// rejected with ADSERR_DEVICE_ACCESS_DENIED, like a const PLC array). Same
// errors as AddArraySymbol.
func (s *Server) AddReadOnlyArraySymbol(name string, dataType uint32, values []any) error {
	_, err := s.table.AddArraySymbol(name, dataType, values, false)
	return err
}
