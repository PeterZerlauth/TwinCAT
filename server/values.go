package server

import (
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Value ergonomics: Add accepts any value ([]byte stays
// the raw image; else EncodeValue), and the string/enum
// helpers spare the caller the wire encoding.

// wireValue converts value to wire bytes. []byte passes
// through as the raw image; nil is empty; anything else
// encodes via the data type.
func wireValue(dataType uint32, value any) ([]byte, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []byte:
		return v, nil
	default:
		return symbol.EncodeValue(dataType, v)
	}
}

// AddStringSymbol adds a STRING symbol; value is
// encoded Latin-1 into a size-byte NUL-terminated buffer.
func (t *SymbolTable) AddStringSymbol(name string, size int, value string, writable bool) (*Symbol, error) {
	img, err := symbol.EncodePlcString(value, size)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"add symbol "+strconv.Quote(name)+": "+err.Error())
	}
	return t.Add(name, symbol.STRING, img, writable)
}

// AddWStringSymbol adds a WSTRING symbol; value is
// encoded UTF-16 into a size-byte buffer (size even, ≥ 2).
func (t *SymbolTable) AddWStringSymbol(name string, size int, value string, writable bool) (*Symbol, error) {
	img, err := symbol.EncodePlcWString(value, size)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"add symbol "+strconv.Quote(name)+": "+err.Error())
	}
	return t.Add(name, symbol.WSTRING, img, writable)
}

// AddEnumSymbol adds a symbol with an explicit PLC type
// name; value is the base type's value (e.g. uint16(2)).
func (t *SymbolTable) AddEnumSymbol(name, typeName string, baseDT uint32, value any, writable bool) (*Symbol, error) {
	return t.AddWithTypeName(name, baseDT, typeName, value, writable)
}

// AddStringSymbol adds a writable STRING symbol of the
// given size; see SymbolTable.AddStringSymbol.
func (s *Server) AddStringSymbol(name string, size int, value string) error {
	_, err := s.table.AddStringSymbol(name, size, value, true)
	return err
}

// AddReadOnlyStringSymbol adds a write-protected STRING.
func (s *Server) AddReadOnlyStringSymbol(name string, size int, value string) error {
	_, err := s.table.AddStringSymbol(name, size, value, false)
	return err
}

// AddWStringSymbol adds a writable WSTRING symbol.
func (s *Server) AddWStringSymbol(name string, size int, value string) error {
	_, err := s.table.AddWStringSymbol(name, size, value, true)
	return err
}

// AddReadOnlyWStringSymbol adds a write-protected WSTRING.
func (s *Server) AddReadOnlyWStringSymbol(name string, size int, value string) error {
	_, err := s.table.AddWStringSymbol(name, size, value, false)
	return err
}

// AddEnumSymbol adds a writable enum-typed symbol with
// an explicit PLC type name; see SymbolTable.AddEnumSymbol.
func (s *Server) AddEnumSymbol(name, typeName string, baseDT uint32, value any) error {
	_, err := s.table.AddEnumSymbol(name, typeName, baseDT, value, true)
	return err
}

// AddReadOnlyEnumSymbol adds a write-protected enum.
func (s *Server) AddReadOnlyEnumSymbol(name, typeName string, baseDT uint32, value any) error {
	_, err := s.table.AddEnumSymbol(name, typeName, baseDT, value, false)
	return err
}
