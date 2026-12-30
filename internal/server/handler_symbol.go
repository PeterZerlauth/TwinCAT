package server

import (
	"bytes"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// symbolName extracts a symbol name from bytes.
// Tolerates one optional trailing NUL.
func symbolName(b []byte) (string, error) {
	if len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	if len(b) == 0 {
		return "", symError(ads.ErrDeviceInvalidParam.Code, "empty symbol name")
	}
	return string(b), nil
}

// splitWriteByName splits a name/value write
// payload at the first NUL.
func splitWriteByName(data []byte) (string, []byte, error) {
	i := bytes.IndexByte(data, 0)
	if i < 0 {
		return "", nil, symError(ads.ErrDeviceInvalidParam.Code,
			"write by name: payload missing NUL after the symbol name")
	}
	name := string(data[:i])
	if name == "" {
		return "", nil, symError(ads.ErrDeviceInvalidParam.Code, "empty symbol name")
	}
	return name, data[i+1:], nil
}

// hookReadName returns the name for value reads,
// or "" for every other index group.
func hookReadName(iGroup uint32, tail []byte) string {
	switch iGroup {
	case ads.IGrpSymValByName:
		name, err := symbolName(tail)
		if err != nil {
			return ""
		}
		return name
	}
	return ""
}

// hookReadWriteName returns a value read/write's
// symbol name, or "" for other index groups.
func hookReadWriteName(iGroup uint32, writeData []byte) string {
	switch iGroup {
	case ads.IGrpSymValByName:
		name, err := symbolName(writeData)
		if err != nil {
			return ""
		}
		return name
	}
	return ""
}
