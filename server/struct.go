package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// SetPackMode sets the layout struct symbols added from
// here on encode with; the default is LayoutAligned, the
// TC3 default DUT layout. Packed fits DUTs declaring a
// pack_mode attribute. Symbols added earlier keep their
// layout.
func (t *SymbolTable) SetPackMode(layout symbol.StructLayout) {
	t.mu.Lock()
	t.packMode = layout
	t.mu.Unlock()
}

// SetPackMode sets the server's struct pack mode for
// struct symbols added from here on; see
// SymbolTable.SetPackMode.
func (s *Server) SetPackMode(layout symbol.StructLayout) {
	s.table.SetPackMode(layout)
}

// AddStructSymbol registers a struct as one BIGTYPE
// symbol; fields encode with the table's pack mode.
func (t *SymbolTable) AddStructSymbol(name string, fields []symbol.StructField, writable bool) (*Symbol, error) {
	return t.AddStructSymbolWithTypeName(name, "", fields, writable)
}

// AddStructSymbolWithTypeName adds a struct symbol whose
// upload carries the PLC type name — the 0xF00E registry
// key client.ReadStructAuto decodes with.
func (t *SymbolTable) AddStructSymbolWithTypeName(name, typeName string, fields []symbol.StructField,
	writable bool,
) (*Symbol, error) {
	t.mu.Lock()
	layout := t.packMode
	t.mu.Unlock()
	image, err := symbol.EncodeStructValue(layout, fields, symbol.FieldValues(fields))
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add struct symbol: "+err.Error())
	}
	return t.AddWithTypeName(name, symbol.BIGTYPE, typeName, image, writable)
}

// AddStructSymbol adds a writable struct symbol, the
// convenience entry point for server owners.
func (s *Server) AddStructSymbol(name string, fields ...symbol.StructField) error {
	_, err := s.table.AddStructSymbol(name, fields, true)
	return err
}

// AddStructSymbolWithTypeName adds a writable struct
// symbol carrying its PLC type name; see
// SymbolTable.AddStructSymbolWithTypeName.
func (s *Server) AddStructSymbolWithTypeName(name, typeName string, fields ...symbol.StructField) error {
	_, err := s.table.AddStructSymbolWithTypeName(name, typeName, fields, true)
	return err
}

// AddReadOnlyStructSymbol adds a read-only struct symbol;
// writes are rejected with ACCESS_DENIED.
func (s *Server) AddReadOnlyStructSymbol(name string, fields ...symbol.StructField) error {
	_, err := s.table.AddStructSymbol(name, fields, false)
	return err
}
