package server

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// AddArraySymbol registers a fixed-size PLC array as one
// BIGTYPE symbol. The *Symbol carries the wire image.
func (t *SymbolTable) AddArraySymbol(name string, dataType uint32, values []any, writable bool) (*Symbol, error) {
	image, err := symbol.EncodeArrayValue(dataType, values)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "add array symbol: "+err.Error())
	}
	return t.Add(name, symbol.BIGTYPE, image, writable)
}

// AddArraySymbol adds a writable fixed-size array symbol,
// the convenience entry point for server owners.
func (s *Server) AddArraySymbol(name string, dataType uint32, values []any) error {
	_, err := s.table.AddArraySymbol(name, dataType, values, true)
	return err
}

// AddReadOnlyArraySymbol adds a read-only
// fixed-size array; writes are denied.
func (s *Server) AddReadOnlyArraySymbol(name string, dataType uint32, values []any) error {
	_, err := s.table.AddArraySymbol(name, dataType, values, false)
	return err
}
