package client

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// regInvalidKeyCode is SYSTEMSERVICE_REGISTRY_INVALIDKEY;
// the import tolerates it for missing delete keys.
const regInvalidKeyCode = 1

// Enumeration buffer sizes used by the C++ Export.
const (
	regEnumValueBufferSize = 0x800
	regEnumKeyBufferSize   = 0x400
)

// EnumerateRegistry walks all values (flag VTD) or all
// child keys (flag keys) of a key, paging until the
// device reports the enumeration exhausted.
func (c *Client) EnumerateRegistry(key RegistryEntry, flag, bufferSize uint32) ([]RegistryEntry, error) {
	if key.KeyLen > len(key.Buffer) {
		return nil, fmt.Errorf("client: registry key length %d exceeds buffer %d", key.KeyLen, len(key.Buffer))
	}
	var entries []RegistryEntry
	for offset := flag; (offset & ads.RegFlagEnumValueMask) == flag; offset++ {
		blob, err := c.ReadWrite(key.Hive, offset, bufferSize, key.Buffer[:key.KeyLen])
		if err != nil {
			if errors.Is(err, ads.ErrDeviceNotFound) {
				return entries, nil // enumeration exhausted
			}
			return nil, err
		}
		entry, err := newRegEntryFromBuffer(blob, key.Hive, flag)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return nil, errors.New("client: overflow in offset detected")
}

// ExportRegistry writes the registry subtree under a
// hive-prefixed key (e.g. `HKEY_LOCAL_MACHINE\SOFTWARE`)
// as .REG text (C++ RegistryAccess::Export).
func (c *Client) ExportRegistry(firstKey string) ([]byte, error) {
	first, err := newRegKeyEntry(firstKey)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString(regFileHeader)
	out.WriteByte('\n')

	// Depth-first walk: children go to the front of the
	// pending queue, so a subtree finishes before its
	// siblings. The C++ inserts at a front iterator
	// captured before the child loop, reversing sibling
	// order; that quirk is mirrored verbatim.
	pending := []RegistryEntry{first}
	for len(pending) > 0 {
		key := pending[0]
		pending = pending[1:]
		b, err := key.Write()
		if err != nil {
			return nil, err
		}
		out.Write(b)

		values, err := c.EnumerateRegistry(key, ads.RegFlagEnumValueVTD, regEnumValueBufferSize)
		if err != nil {
			return nil, err
		}
		for _, v := range values {
			b, err := v.Write()
			if err != nil {
				return nil, err
			}
			out.Write(b)
		}

		children, err := c.EnumerateRegistry(key, ads.RegFlagEnumKeys, regEnumKeyBufferSize)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			child.Buffer = joinRegKeyPath(key.Buffer[:key.KeyLen-1], child.Buffer)
			child.KeyLen += len(key.Buffer)
			pending = append([]RegistryEntry{child}, pending...)
		}
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// ImportRegistry writes parsed .REG entries to the device
// (C++ RegistryAccess::Import): key entries select the
// current key or delete it, value entries are written
// under the current key.
func (c *Client) ImportRegistry(data []byte) error {
	entries, err := ParseRegFile(data)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil // header-only file
	}
	var currentKey RegistryEntry
	for i := range entries {
		next := &entries[i]
		if next.KeyLen > 0 {
			currentKey = *next
			if !currentKey.IsForDeletion() {
				continue
			}
			if err := c.Write(currentKey.Hive, 0, currentKey.Buffer); err != nil {
				if ads.ErrorCode(err) == regInvalidKeyCode {
					continue // key already gone: that is what we wanted
				}
				return fmt.Errorf("client: failed to delete registry key: %w", err)
			}
			continue
		}
		// Value: prepend the current key path (NUL-terminated).
		buf := make([]byte, 0, currentKey.KeyLen+len(next.Buffer))
		buf = append(buf, currentKey.Buffer...)
		buf = append(buf, next.Buffer...)
		if err := c.Write(currentKey.Hive, 0, buf); err != nil {
			return fmt.Errorf("client: failed to write registry value: %w", err)
		}
	}
	return nil
}

// joinRegKeyPath builds parent + "\\" + child, collapsing
// the two NUL terminators into one.
func joinRegKeyPath(parent, child []byte) []byte {
	full := make([]byte, 0, len(parent)+1+len(child))
	full = append(full, parent...)
	full = append(full, '\\')
	full = append(full, child...)
	return full
}
