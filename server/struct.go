package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// AddStructSymbol registers a struct as one
// BIGTYPE symbol; fields use the TC3 default layout.
func (t *SymbolTable) AddStructSymbol(name string, fields []ads.StructField, writable bool) (*Symbol, error) {
	image, err := ads.EncodeStructValue(ads.LayoutAligned, fields, ads.FieldValues(fields))
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add struct symbol: "+err.Error())
	}
	return t.Add(name, ads.DTBigType, image, writable)
}

// AddStructSymbol adds a writable struct symbol, the
// convenience entry point for server owners.
func (s *Server) AddStructSymbol(name string, fields ...ads.StructField) error {
	_, err := s.table.AddStructSymbol(name, fields, true)
	return err
}

// AddReadOnlyStructSymbol adds a read-only struct symbol;
// writes are rejected with ACCESS_DENIED.
func (s *Server) AddReadOnlyStructSymbol(name string, fields ...ads.StructField) error {
	_, err := s.table.AddStructSymbol(name, fields, false)
	return err
}
