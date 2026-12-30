package symbol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
)

// Reflection codec: derives a wire layout from a Go type
// and moves values across images. Fixed-size types only;
// [N]byte / [N]uint16 ride as STRING/WSTRING buffers.
// LayoutAligned (the TC3 default) pads fields to their
// natural alignment; LayoutPacked packs them tight.

// ReflectType reports a Go type's ADS data type code and
// its wire image size under the layout.
func ReflectType(layout StructLayout, t reflect.Type) (dt uint32, size int, ok bool) {
	dt, ok = goTypeToDataType(t)
	if !ok {
		return 0, 0, false
	}
	size, _, ok = reflectLayout(t, layout)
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
		return nil, rv, errors.New("ads: reflect: nil value")
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, rv, fmt.Errorf("ads: reflect: nil %s pointer", rv.Type())
		}
		if rv.Type().Elem().Kind() == reflect.Pointer {
			return nil, rv, errors.New("ads: reflect: pointer-to-pointer not supported")
		}
		rv = rv.Elem()
	}
	return rv.Type(), rv, nil
}

// ReflectEncode packs rv (of type t) into its wire image
// under the layout; padding gaps stay zero.
func ReflectEncode(layout StructLayout, t reflect.Type, rv reflect.Value) ([]byte, error) {
	size, _, ok := reflectLayout(t, layout)
	if !ok {
		return nil, fmt.Errorf("ads: reflect encode: %s has no fixed wire size", t)
	}
	if !rv.IsValid() {
		return nil, fmt.Errorf("ads: reflect encode: invalid value for %s", t)
	}
	if rv.Type() != t {
		return nil, fmt.Errorf("ads: reflect encode: got %s, want %s", rv.Type(), t)
	}
	out := make([]byte, size)
	if err := reflectFill(layout, t, rv, out, 0); err != nil {
		return nil, err
	}
	return out, nil
}

// ReflectDecode unpacks data into the value rv points at.
// rv must be settable (addressable) and of type t; the
// image must match t's size under the layout exactly.
func ReflectDecode(layout StructLayout, t reflect.Type, rv reflect.Value, data []byte) error {
	size, _, ok := reflectLayout(t, layout)
	if !ok {
		return fmt.Errorf("ads: reflect decode: %s has no fixed wire size", t)
	}
	if !rv.IsValid() {
		return errors.New("ads: reflect decode: invalid target value")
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
	return reflectRead(layout, t, rv, data, 0)
}

// ScalarDT maps a scalar Go type to the ADS data type
// code of its wire image; composites give false.
func ScalarDT(t reflect.Type) (uint32, bool) {
	switch t.Kind() {
	case reflect.Bool:
		return BOOL, true
	case reflect.Int8:
		return SINT, true
	case reflect.Int16:
		return INT, true
	case reflect.Int32:
		return DINT, true
	case reflect.Int64:
		return LINT, true
	case reflect.Uint8:
		return BYTE, true
	case reflect.Uint16:
		return WORD, true
	case reflect.Uint32:
		return DWORD, true
	case reflect.Uint64:
		return LWORD, true
	case reflect.Float32:
		return REAL, true
	case reflect.Float64:
		return LREAL, true
	}
	return 0, false
}

// goTypeToDataType maps a Go kind to the ADS data type
// code of its wire image; composites report BIGTYPE.
func goTypeToDataType(t reflect.Type) (uint32, bool) {
	if dt, ok := ScalarDT(t); ok {
		return dt, true
	}
	switch t.Kind() {
	case reflect.Struct:
		return BIGTYPE, true
	case reflect.Array:
		if t.Len() == 0 {
			return 0, false
		}
		switch t.Elem().Kind() {
		case reflect.Uint8:
			return STRING, true
		case reflect.Uint16:
			return WSTRING, true
		}
		return BIGTYPE, true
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

// reflectLayout returns t's wire size and natural
// alignment under the layout. Char arrays align to 1
// (strings never gap); nested structs to their largest
// member's alignment, capped at 8; array elements pack
// tight (struct sizes are alignment multiples).
func reflectLayout(t reflect.Type, layout StructLayout) (size, align int, ok bool) {
	switch t.Kind() {
	case reflect.Array:
		if t.Len() == 0 {
			return 0, 0, false
		}
		es, ea, ok := reflectLayout(t.Elem(), layout)
		if !ok {
			return 0, 0, false
		}
		if k := t.Elem().Kind(); k == reflect.Uint8 || k == reflect.Uint16 {
			return es * t.Len(), 1, true
		}
		return es * t.Len(), ea, true
	case reflect.Struct:
		_, size, align, ok := reflectStructOffsets(t, layout)
		return size, align, ok
	}
	switch t.Kind() {
	case reflect.Bool, reflect.Int8, reflect.Uint8:
		return 1, 1, true
	case reflect.Int16, reflect.Uint16:
		return 2, 2, true
	case reflect.Int32, reflect.Uint32, reflect.Float32:
		return 4, 4, true
	case reflect.Int64, reflect.Uint64, reflect.Float64:
		return 8, 8, true
	}
	return 0, 0, false
}

// reflectStructOffsets returns each struct field's image
// offset, the total size and the largest field alignment.
// Unexported fields or unsupported types report false.
func reflectStructOffsets(t reflect.Type, layout StructLayout) (offsets []int, size, align int, ok bool) {
	offsets = make([]int, t.NumField())
	off := 0
	align = 1
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			return nil, 0, 0, false // unexported: no wire form
		}
		fs, fa, ok := reflectLayout(f.Type, layout)
		if !ok {
			return nil, 0, 0, false
		}
		if layout == LayoutAligned {
			if off%fa != 0 {
				off += fa - off%fa
			}
			if fa > align {
				align = fa
			}
		}
		offsets[i] = off
		off += fs
	}
	if off == 0 {
		return nil, 0, 0, false
	}
	if layout == LayoutAligned && off%align != 0 {
		off += align - off%align
	}
	return offsets, off, align, true
}

// reflectFill packs rv into out[off:] per t's layout.
func reflectFill(layout StructLayout, t reflect.Type, rv reflect.Value, out []byte, off int) error {
	switch t.Kind() {
	case reflect.Array:
		return fillArray(layout, t, rv, out, off)
	case reflect.Struct:
		offsets, _, _, ok := reflectStructOffsets(t, layout)
		if !ok {
			return fmt.Errorf("ads: reflect encode: %s has no fixed wire size", t)
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if err := reflectFill(layout, f.Type, rv.Field(i), out, off+offsets[i]); err != nil {
				return fmt.Errorf("ads: reflect encode: field %s: %w", f.Name, err)
			}
		}
		return nil
	default:
		return fillScalar(layout, t, rv, out, off)
	}
}

// fillScalar encodes one scalar field into out[off:].
func fillScalar(layout StructLayout, t reflect.Type, rv reflect.Value, out []byte, off int) error {
	sz, _, ok := reflectLayout(t, layout)
	if !ok {
		return fmt.Errorf("ads: reflect encode: %s has no fixed wire size", t)
	}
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
	if len(b) != sz {
		return fmt.Errorf("ads: reflect encode: %s encoded to %d bytes, want %d",
			t, len(b), sz)
	}
	copy(out[off:], b)
	return nil
}

// fillArray packs a fixed array; char arrays pass
// through as raw STRING/WSTRING buffers.
func fillArray(layout StructLayout, t reflect.Type, rv reflect.Value, out []byte, off int) error {
	es, _, ok := reflectLayout(t.Elem(), layout)
	if !ok {
		return fmt.Errorf("ads: reflect encode: element type %s has no fixed wire size", t.Elem())
	}
	switch t.Elem().Kind() {
	case reflect.Uint8:
		for i := 0; i < t.Len(); i++ {
			out[off+i] = byte(rv.Index(i).Uint())
		}
		return nil
	case reflect.Uint16:
		for i := 0; i < t.Len(); i++ {
			binary.LittleEndian.PutUint16(out[off+2*i:], uint16(rv.Index(i).Uint()))
		}
		return nil
	}
	for i := 0; i < t.Len(); i++ {
		if err := reflectFill(layout, t.Elem(), rv.Index(i), out, off+i*es); err != nil {
			return fmt.Errorf("ads: reflect encode: element %d: %w", i, err)
		}
	}
	return nil
}

// reflectRead unpacks data[off:] into rv per t's layout.
func reflectRead(layout StructLayout, t reflect.Type, rv reflect.Value, data []byte, off int) error {
	switch t.Kind() {
	case reflect.Array:
		return readArray(layout, t, rv, data, off)
	case reflect.Struct:
		offsets, _, _, ok := reflectStructOffsets(t, layout)
		if !ok {
			return fmt.Errorf("ads: reflect decode: %s has no fixed wire size", t)
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if err := reflectRead(layout, f.Type, rv.Field(i), data, off+offsets[i]); err != nil {
				return fmt.Errorf("ads: reflect decode: field %s: %w", f.Name, err)
			}
		}
		return nil
	default:
		return readScalar(layout, t, rv, data, off)
	}
}

// readScalar decodes one scalar field from data[off:].
func readScalar(layout StructLayout, t reflect.Type, rv reflect.Value, data []byte, off int) error {
	sz, _, ok := reflectLayout(t, layout)
	if !ok {
		return fmt.Errorf("ads: reflect decode: %s has no fixed wire size", t)
	}
	dt, _ := goTypeToDataType(t)
	v, err := DecodeValue(dt, data[off:off+sz])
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

// readArray fills a fixed array from data; char arrays
// take the bytes as-is.
func readArray(layout StructLayout, t reflect.Type, rv reflect.Value, data []byte, off int) error {
	es, _, ok := reflectLayout(t.Elem(), layout)
	if !ok {
		return fmt.Errorf("ads: reflect decode: element type %s has no fixed wire size", t.Elem())
	}
	switch t.Elem().Kind() {
	case reflect.Uint8:
		for i := 0; i < t.Len(); i++ {
			rv.Index(i).SetUint(uint64(data[off+i]))
		}
		return nil
	case reflect.Uint16:
		for i := 0; i < t.Len(); i++ {
			rv.Index(i).SetUint(uint64(binary.LittleEndian.Uint16(data[off+2*i:])))
		}
		return nil
	}
	for i := 0; i < t.Len(); i++ {
		if err := reflectRead(layout, t.Elem(), rv.Index(i), data, off+i*es); err != nil {
			return fmt.Errorf("ads: reflect decode: element %d: %w", i, err)
		}
	}
	return nil
}
