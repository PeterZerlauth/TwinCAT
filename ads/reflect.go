package ads

import (
	"encoding/binary"
	"fmt"
	"reflect"
)

// Reflection codec: derives a wire layout from a Go type
// and moves values across packed images. Fixed-size types
// only; [N]byte / [N]uint16 ride as STRING/WSTRING
// buffers, passed through as raw bytes.

// ReflectType reports a Go type's ADS data type code and
// the packed wire size of its image.
func ReflectType(t reflect.Type) (dt uint32, size int, ok bool) {
	dt, ok = goTypeToDataType(t)
	if !ok {
		return 0, 0, false
	}
	size, ok = reflectSize(t)
	if !ok {
		return 0, 0, false
	}
	return dt, size, true
}

// ReflectBase resolves value to its base type and the
// value to encode; a pointer unwraps to its element.
func ReflectBase(value any) (base reflect.Type, src reflect.Value, err error) {
	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return nil, rv, fmt.Errorf("ads: reflect: nil value")
	}
	if rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return nil, rv, fmt.Errorf("ads: reflect: nil %s pointer", rv.Type())
		}
		if rv.Type().Elem().Kind() == reflect.Ptr {
			return nil, rv, fmt.Errorf("ads: reflect: pointer-to-pointer not supported")
		}
		rv = rv.Elem()
	}
	return rv.Type(), rv, nil
}

// ReflectEncode packs rv (of type t) into its wire image.
func ReflectEncode(t reflect.Type, rv reflect.Value) ([]byte, error) {
	size, ok := reflectSize(t)
	if !ok {
		return nil, fmt.Errorf("ads: reflect encode: %s has no fixed wire size", t)
	}
	if !rv.IsValid() {
		return nil, fmt.Errorf("ads: reflect encode: invalid value for %s", t)
	}
	if rv.Type() != t {
		return nil, fmt.Errorf("ads: reflect encode: got %s, want %s", rv.Type(), t)
	}
	out := make([]byte, 0, size)
	if err := reflectAppend(t, rv, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ReflectDecode unpacks data into the value rv points at.
// rv must be settable (addressable) and of type t.
func ReflectDecode(t reflect.Type, rv reflect.Value, data []byte) error {
	size, ok := reflectSize(t)
	if !ok {
		return fmt.Errorf("ads: reflect decode: %s has no fixed wire size", t)
	}
	if !rv.IsValid() {
		return fmt.Errorf("ads: reflect decode: invalid target value")
	}
	if rv.Type() != t {
		return fmt.Errorf("ads: reflect decode: got %s, want %s", rv.Type(), t)
	}
	if !rv.CanSet() {
		return fmt.Errorf("ads: reflect decode: target %s is not settable", t)
	}
	if len(data) != size {
		return fmt.Errorf("ads: reflect decode: image is %d bytes, %s needs %d",
			len(data), t, size)
	}
	return reflectUnpack(t, rv, data)
}

// ScalarDT maps a scalar Go type to the ADS data type
// code of its wire image; composites give false.
func ScalarDT(t reflect.Type) (uint32, bool) {
	switch t.Kind() {
	case reflect.Bool:
		return DTBool, true
	case reflect.Int8:
		return DTSInt, true
	case reflect.Int16:
		return DTInt, true
	case reflect.Int32:
		return DTDInt, true
	case reflect.Int64:
		return DTLInt, true
	case reflect.Uint8:
		return DTByte, true
	case reflect.Uint16:
		return DTWord, true
	case reflect.Uint32:
		return DTDWord, true
	case reflect.Uint64:
		return DTLWord, true
	case reflect.Float32:
		return DTReal, true
	case reflect.Float64:
		return DTLReal, true
	}
	return 0, false
}

// goTypeToDataType maps a Go kind to the ADS data type
// code of its wire image; composites report DTBigType.
func goTypeToDataType(t reflect.Type) (uint32, bool) {
	if dt, ok := ScalarDT(t); ok {
		return dt, true
	}
	switch t.Kind() {
	case reflect.Struct:
		return DTBigType, true
	case reflect.Array:
		if t.Len() == 0 {
			return 0, false
		}
		switch t.Elem().Kind() {
		case reflect.Uint8:
			return DTString, true
		case reflect.Uint16:
			return DTWString, true
		}
		return DTBigType, true
	}
	return 0, false
}

// scalarBases maps scalar kinds to their unnamed base
// types; named scalars convert to these before EncodeValue.
var scalarBases = map[reflect.Kind]reflect.Type{
	reflect.Bool:    reflect.TypeOf(false),
	reflect.Int8:    reflect.TypeOf(int8(0)),
	reflect.Int16:   reflect.TypeOf(int16(0)),
	reflect.Int32:   reflect.TypeOf(int32(0)),
	reflect.Int64:   reflect.TypeOf(int64(0)),
	reflect.Uint8:   reflect.TypeOf(uint8(0)),
	reflect.Uint16:  reflect.TypeOf(uint16(0)),
	reflect.Uint32:  reflect.TypeOf(uint32(0)),
	reflect.Uint64:  reflect.TypeOf(uint64(0)),
	reflect.Float32: reflect.TypeOf(float32(0)),
	reflect.Float64: reflect.TypeOf(float64(0)),
}

// reflectSize returns the packed wire size of t; false
// for variable-size or unsupported types.
func reflectSize(t reflect.Type) (int, bool) {
	switch t.Kind() {
	case reflect.Bool, reflect.Int8, reflect.Uint8:
		return 1, true
	case reflect.Int16, reflect.Uint16:
		return 2, true
	case reflect.Int32, reflect.Uint32, reflect.Float32:
		return 4, true
	case reflect.Int64, reflect.Uint64, reflect.Float64:
		return 8, true
	case reflect.Array:
		es, ok := reflectSize(t.Elem())
		if !ok || t.Len() == 0 {
			return 0, false
		}
		return es * t.Len(), true
	case reflect.Struct:
		total := 0
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" {
				return 0, false // unexported fields have no wire form
			}
			fs, ok := reflectSize(f.Type)
			if !ok {
				return 0, false
			}
			total += fs
		}
		if total == 0 {
			return 0, false
		}
		return total, true
	}
	return 0, false
}

// reflectAppend packs rv into out per t's layout.
func reflectAppend(t reflect.Type, rv reflect.Value, out *[]byte) error {
	switch t.Kind() {
	case reflect.Array:
		return appendArray(t, rv, out)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if err := reflectAppend(f.Type, rv.Field(i), out); err != nil {
				return fmt.Errorf("ads: reflect encode: field %s: %w", f.Name, err)
			}
		}
		return nil
	default:
		dt, _ := goTypeToDataType(t)
		ev := rv
		if base := scalarBases[t.Kind()]; t.Name() != "" && base != nil {
			// EncodeValue switches on concrete types;
			// named scalars convert to their base form.
			ev = rv.Convert(base)
		}
		b, err := EncodeValue(dt, ev.Interface())
		if err != nil {
			return fmt.Errorf("ads: reflect encode: %s: %w", t, err)
		}
		*out = append(*out, b...)
		return nil
	}
}

// appendArray packs a fixed array; char arrays pass
// through as raw STRING/WSTRING buffers.
func appendArray(t reflect.Type, rv reflect.Value, out *[]byte) error {
	switch t.Elem().Kind() {
	case reflect.Uint8:
		for i := 0; i < t.Len(); i++ {
			*out = append(*out, byte(rv.Index(i).Uint()))
		}
		return nil
	case reflect.Uint16:
		for i := 0; i < t.Len(); i++ {
			var b [2]byte
			binary.LittleEndian.PutUint16(b[:], uint16(rv.Index(i).Uint()))
			*out = append(*out, b[:]...)
		}
		return nil
	}
	for i := 0; i < t.Len(); i++ {
		if err := reflectAppend(t.Elem(), rv.Index(i), out); err != nil {
			return fmt.Errorf("ads: reflect encode: element %d: %w", i, err)
		}
	}
	return nil
}

// reflectUnpack fills rv from data per t's layout.
func reflectUnpack(t reflect.Type, rv reflect.Value, data []byte) error {
	switch t.Kind() {
	case reflect.Array:
		return unpackArray(t, rv, data)
	case reflect.Struct:
		off := 0
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			fs, _ := reflectSize(f.Type)
			if err := reflectUnpack(f.Type, rv.Field(i), data[off:off+fs]); err != nil {
				return fmt.Errorf("ads: reflect decode: field %s: %w", f.Name, err)
			}
			off += fs
		}
		return nil
	default:
		dt, _ := goTypeToDataType(t)
		v, err := DecodeValue(dt, data)
		if err != nil {
			return fmt.Errorf("ads: reflect decode: %s: %w", t, err)
		}
		sv := reflect.ValueOf(v)
		if sv.Type() != rv.Type() {
			// Named types with a matching base (type G
			// int16) convert; kinds never mix.
			sv = sv.Convert(rv.Type())
		}
		rv.Set(sv)
		return nil
	}
}

// unpackArray fills a fixed array from data; char arrays
// take the bytes as-is.
func unpackArray(t reflect.Type, rv reflect.Value, data []byte) error {
	es := t.Elem()
	switch es.Kind() {
	case reflect.Uint8:
		for i := 0; i < t.Len(); i++ {
			rv.Index(i).SetUint(uint64(data[i]))
		}
		return nil
	case reflect.Uint16:
		for i := 0; i < t.Len(); i++ {
			rv.Index(i).SetUint(uint64(binary.LittleEndian.Uint16(data[2*i:])))
		}
		return nil
	}
	fs, _ := reflectSize(es)
	off := 0
	for i := 0; i < t.Len(); i++ {
		if err := reflectUnpack(es, rv.Index(i), data[off:off+fs]); err != nil {
			return fmt.Errorf("ads: reflect decode: element %d: %w", i, err)
		}
		off += fs
	}
	return nil
}
