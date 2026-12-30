package client

import (
	"fmt"
	"reflect"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Typed reflection support: ReadReflect/WriteReflect move
// values across the wire using a Go type's layout.

// ReadReflect reads a symbol and decodes it into ptr,
// a non-nil pointer to a fixed-layout value; the layout
// is the client's pack mode (SetPackMode).
func (c *Client) ReadReflect(name string, ptr any) error {
	rv := reflect.ValueOf(ptr)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("client.ReadReflect: %s: ptr must be a non-nil pointer", name)
	}
	if rv.Type().Elem().Kind() == reflect.Pointer {
		return fmt.Errorf("client.ReadReflect: %s: pointer-to-pointer not supported", name)
	}
	layout := c.structPackMode()
	base := rv.Type().Elem()
	dt, size, ok := symbol.ReflectType(layout, base)
	if !ok {
		return fmt.Errorf("client.ReadReflect: %s: %s has no fixed wire layout", name, base)
	}
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if err := reflectDrift(name, entry, dt, size); err != nil {
		return err
	}
	// The upload's IOffset is not always a handle (TC3
	// reports addresses); resolve the real one via 0xF003.
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	data, err := c.ReadByHandle(handle, entry.Size)
	if err != nil {
		return err
	}
	return symbol.ReflectDecode(layout, base, rv.Elem(), data)
}

// WriteReflect encodes value by its Go type and writes
// it to the symbol. value may be a pointer or a plain
// value; the layout is the client's pack mode.
func (c *Client) WriteReflect(name string, value any) error {
	base, src, err := symbol.ReflectBase(value)
	if err != nil {
		return fmt.Errorf("client.WriteReflect: %s: %w", name, err)
	}
	layout := c.structPackMode()
	dt, size, ok := symbol.ReflectType(layout, base)
	if !ok {
		return fmt.Errorf("client.WriteReflect: %s: %s has no fixed wire layout", name, base)
	}
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if err := reflectDrift(name, entry, dt, size); err != nil {
		return err
	}
	data, err := symbol.ReflectEncode(layout, base, src)
	if err != nil {
		return fmt.Errorf("client.WriteReflect: %s: %w", name, err)
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}

// reflectDrift rejects symbols whose wire type or size
// disagree with the Go type's layout.
func reflectDrift(name string, entry symbol.SymbolEntry, dt uint32, size int) error {
	if entry.DataType != dt {
		return fmt.Errorf("client: %s is %s (0x%X), not %s (0x%X)",
			name, symbol.DataTypeName(entry.DataType), entry.DataType,
			symbol.DataTypeName(dt), dt)
	}
	if uint64(entry.Size) != uint64(size) {
		return fmt.Errorf("client: %s is %d bytes, the Go type needs %d",
			name, entry.Size, size)
	}
	return nil
}
