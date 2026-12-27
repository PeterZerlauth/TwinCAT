package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// valueTypeFor maps the 11 scalar Go types to
// their ADS data type code and wire size.
func valueTypeFor[T any]() (uint32, uint32, bool) {
	var t T
	switch any(t).(type) {
	case bool:
		return ads.DTBool, 1, true
	case int8:
		return ads.DTSInt, 1, true
	case int16:
		return ads.DTInt, 2, true
	case int32:
		return ads.DTDInt, 4, true
	case int64:
		return ads.DTLInt, 8, true
	case uint8:
		return ads.DTByte, 1, true
	case uint16:
		return ads.DTWord, 2, true
	case uint32:
		return ads.DTDWord, 4, true
	case uint64:
		return ads.DTLWord, 8, true
	case float32:
		return ads.DTReal, 4, true
	case float64:
		return ads.DTLReal, 8, true
	default:
		return 0, 0, false
	}
}

// valueEntry resolves name and verifies the
// symbol's type and size match T exactly.
func valueEntry[T any](c *Client, name string) (ads.SymbolEntry, uint32, error) {
	dt, size, ok := valueTypeFor[T]()
	if !ok {
		var zero T
		return ads.SymbolEntry{}, 0, fmt.Errorf("client: unsupported value type %T", zero)
	}
	entry, err := c.symInfoFor(name)
	if err != nil {
		return ads.SymbolEntry{}, 0, err
	}
	if entry.DataType != dt || entry.Size != size {
		return ads.SymbolEntry{}, 0, fmt.Errorf(
			"client: %s is %s (%d bytes), want %s (%d bytes)",
			name, ads.DataTypeName(entry.DataType), entry.Size,
			ads.DataTypeName(dt), size)
	}
	return entry, dt, nil
}

// ReadValue reads name and decodes the value as T.
// T must match the symbol's declared type exactly.
func ReadValue[T any](c *Client, name string) (T, error) {
	var zero T
	entry, dt, err := valueEntry[T](c, name)
	if err != nil {
		return zero, err
	}
	data, err := c.ReadByHandle(entry.IOffset, entry.Size)
	if err != nil {
		return zero, err
	}
	decoded, err := ads.DecodeValue(dt, data)
	if err != nil {
		return zero, err
	}
	out, ok := decoded.(T)
	if !ok {
		return zero, fmt.Errorf("client: %s: value does not match %T", name, zero)
	}
	return out, nil
}

// WriteValue encodes v and writes it to name. T must
// match the symbol's declared type exactly.
func WriteValue[T any](c *Client, name string, v T) error {
	entry, dt, err := valueEntry[T](c, name)
	if err != nil {
		return err
	}
	data, err := ads.EncodeValue(dt, v)
	if err != nil {
		return err
	}
	return c.WriteByHandle(entry.IOffset, data)
}
