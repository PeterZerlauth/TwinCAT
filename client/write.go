package client

import (
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Write encodes v with the symbol's data type (from the cache or one
// SymbolInfo round-trip) and writes the whole value by handle. The encoded
// size always matches the type, satisfying the server's exact-size rule.
// STRING and WSTRING symbols take a Go string and encode it into the
// symbol's fixed NUL-terminated buffer (ads.EncodePlcString /
// EncodePlcWString); text longer than the declared buffer is an error.
// BIGTYPE (struct/array/user-defined) symbols take the raw []byte memory
// image and reject images whose length differs from the declared symbol
// size. It is the typed counterpart of the C++ AdsVariable<T>::operator=.
func (c *Client) Write(name string, v any) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	var data []byte
	switch entry.DataType {
	case ads.DTString:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("client.Write: %s is a STRING, got %T", name, v)
		}
		data, err = ads.EncodePlcString(s, int(entry.Size))
	case ads.DTWString:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("client.Write: %s is a WSTRING, got %T", name, v)
		}
		data, err = ads.EncodePlcWString(s, int(entry.Size))
	case ads.DTBigType:
		// The raw memory image: pass it through, but check the length
		// against the declared symbol size up front — the server would
		// reject a mismatch anyway (exact-size write rule).
		b, ok := v.([]byte)
		if !ok {
			return fmt.Errorf("client.Write: %s is a BIGTYPE, got %T", name, v)
		}
		if len(b) != int(entry.Size) {
			return fmt.Errorf("client.Write: %s is a BIGTYPE of %d bytes, got %d",
				name, entry.Size, len(b))
		}
		data, err = ads.EncodeValue(entry.DataType, v)
	default:
		data, err = ads.EncodeValue(entry.DataType, v)
	}
	if err != nil {
		return err
	}
	return c.WriteByHandle(entry.IOffset, data)
}

// WriteRaw writes data to an arbitrary index group (CmdWrite): the
// 12-byte request header {group, offset, len(data)} followed by the data.
// A nonzero response Result is returned as an *ads.Error.
func (c *Client) WriteRaw(indexGroup, indexOffset uint32, data []byte) error {
	dst, err := c.target()
	if err != nil {
		return err
	}
	req := ads.WriteRequest{IGroup: indexGroup, IOffset: indexOffset, Size: uint32(len(data)), Data: data}
	_, respPayload, err := c.request(dst, ads.CmdWrite, req.Encode())
	if err != nil {
		if indexGroup == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(indexOffset)
		}
		return err
	}
	wr, err := ads.ParseWriteResponse(respPayload)
	if err != nil {
		return err
	}
	if wr.Result != 0 {
		if indexGroup == ads.IGrpSymValByHnd && wr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateHandle(indexOffset)
		}
		return ads.Check(wr.Result, "client.WriteRaw")
	}
	return nil
}

// WriteByHandle writes data to the value behind handle (index group 0xF005,
// IGrpSymValByHnd). The server requires the data size to match the symbol's
// size exactly and refuses read-only symbols; a missing handle invalidates
// its cache entries.
func (c *Client) WriteByHandle(handle uint32, data []byte) error {
	return c.WriteRaw(ads.IGrpSymValByHnd, handle, data)
}

// WriteByName writes data to the value behind name. Like AdsLib, the
// name is first resolved to a handle and the write goes by handle —
// the reference flow. The server also serves direct 0xF004 writes
// (name + NUL + value in the write data, a server-defined convention),
// but the handle pair is the grounded path.
func (c *Client) WriteByName(name string, data []byte) error {
	handle, err := c.GetHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
