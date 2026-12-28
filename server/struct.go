package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// SetPackMode sets the layout struct symbols added from
// here on encode with; the default is LayoutAligned, the
// TC3 default DUT layout. Packed fits DUTs declaring a
// pack_mode attribute. Symbols added earlier keep their
// layout.
func (t *SymbolTable) SetPackMode(layout ads.StructLayout) {
	t.mu.Lock()
	t.packMode = layout
	t.mu.Unlock()
}

// SetPackMode sets the server's struct pack mode for
// struct symbols added from here on; see
// SymbolTable.SetPackMode.
func (s *Server) SetPackMode(layout ads.StructLayout) {
	s.table.SetPackMode(layout)
}

// AddStructSymbol registers a struct as one BIGTYPE
// symbol; fields encode with the table's pack mode.
func (t *SymbolTable) AddStructSymbol(name string, fields []ads.StructField, writable bool) (*Symbol, error) {
	t.mu.Lock()
	layout := t.packMode
	t.mu.Unlock()
	image, err := ads.EncodeStructValue(layout, fields, ads.FieldValues(fields))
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
