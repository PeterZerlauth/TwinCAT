package server

import (
	"fmt"
	"reflect"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Reflect-bound symbols derive their wire layout from a
// Go type; a pointer source binds the value live.

// liveSym binds a symbol to a Go value. The table mutex
// serialises encode/decode; the owner guards their own
// concurrent access to the value.
type liveSym struct {
	typ    reflect.Type
	val    reflect.Value // settable view of the owner's value
	layout symbol.StructLayout
}

// encode packs the live value into its wire image.
func (l *liveSym) encode() ([]byte, error) {
	return symbol.ReflectEncode(l.layout, l.typ, l.val)
}

// decode unpacks data into the owner's Go value.
func (l *liveSym) decode(data []byte) error {
	return symbol.ReflectDecode(l.layout, l.typ, l.val, data)
}

// readValue returns s.Value, re-encoding live symbols so
// reads see the owner's latest value. Caller holds t.mu.
func (s *Symbol) readValue() ([]byte, error) {
	if s.live == nil {
		return s.Value, nil
	}
	fresh, err := s.live.encode()
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"read symbol "+strconv.Quote(s.Name)+": "+err.Error())
	}
	s.Value = fresh
	return fresh, nil
}

// AddReflectSymbol registers a symbol whose wire layout
// comes from value's Go type and the table's pack mode;
// a pointer source binds it live. A plain value is
// encoded once as a snapshot.
func (t *SymbolTable) AddReflectSymbol(name string, value any, writable bool) (*Symbol, error) {
	t.mu.Lock()
	layout := t.packMode
	t.mu.Unlock()
	base, src, err := symbol.ReflectBase(value)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"add symbol "+strconv.Quote(name)+": "+err.Error())
	}
	dt, _, ok := symbol.ReflectType(layout, base)
	if !ok {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("add symbol %s: %s has no fixed wire layout", strconv.Quote(name), base))
	}
	image, err := symbol.ReflectEncode(layout, base, src)
	if err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"add symbol "+strconv.Quote(name)+": "+err.Error())
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.symbols[name]; exists {
		return nil, symError(ads.ErrDeviceExists.Code, "add symbol "+strconv.Quote(name))
	}
	flags := uint32(0)
	if !writable {
		flags |= symbol.SymFlagReadOnly
	}
	s := &Symbol{
		Name:     name,
		DataType: dt,
		TypeName: base.String(),
		Value:    image,
		Writable: writable,
		Flags:    flags,
		Handle:   uint32(len(t.order) + 1),
	}
	// A pointer source is addressable: bind it live so
	// reads encode from and writes decode into the value.
	if src.CanAddr() {
		s.live = &liveSym{typ: base, val: src, layout: layout}
	}
	t.symbols[name] = s
	t.order = append(t.order, s)
	return s.clone(), nil
}

// AddReflectSymbol adds a writable symbol bound to
// value's Go type; see SymbolTable.AddReflectSymbol.
func (s *Server) AddReflectSymbol(name string, value any) error {
	_, err := s.table.AddReflectSymbol(name, value, true)
	return err
}

// AddReadOnlyReflectSymbol adds a write-protected
// reflect symbol; writes are rejected with ACCESS_DENIED.
func (s *Server) AddReadOnlyReflectSymbol(name string, value any) error {
	_, err := s.table.AddReflectSymbol(name, value, false)
	return err
}
