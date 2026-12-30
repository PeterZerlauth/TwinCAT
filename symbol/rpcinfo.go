package symbol

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// RpcParamInfo declares one RPC parameter.
type RpcParamInfo struct {
	DataType uint32
	Size     int
}

// RpcMethodInfo is a 0xF012 method declaration.
type RpcMethodInfo struct {
	Ret RpcParamInfo
	In  []RpcParamInfo
	Out []RpcParamInfo
}

// EncodeRpcMethodInfo serializes a declaration.
// Layout: ret{dt,sz} inCount in[] outCount out[].
func EncodeRpcMethodInfo(m RpcMethodInfo) []byte {
	b := make([]byte, 0, 12+8*(len(m.In)+len(m.Out)))
	u32 := func(v uint32) {
		var t [4]byte
		binary.LittleEndian.PutUint32(t[:], v)
		b = append(b, t[:]...)
	}
	u32(m.Ret.DataType)
	u32(uint32(m.Ret.Size))
	u32(uint32(len(m.In)))
	for _, p := range m.In {
		u32(p.DataType)
		u32(uint32(p.Size))
	}
	u32(uint32(len(m.Out)))
	for _, p := range m.Out {
		u32(p.DataType)
		u32(uint32(p.Size))
	}
	return b
}

// ParseRpcMethodInfo parses a 0xF012 declaration.
func ParseRpcMethodInfo(b []byte) (RpcMethodInfo, error) {
	var m RpcMethodInfo
	off := 0
	u32 := func() (uint32, error) {
		if off+4 > len(b) {
			return 0, fmt.Errorf("ads: rpc declaration truncated at %d", off)
		}
		v := binary.LittleEndian.Uint32(b[off:])
		off += 4
		return v, nil
	}
	params := func(n uint32) ([]RpcParamInfo, error) {
		if uint64(off)+uint64(n)*8 > uint64(len(b)) {
			return nil, errors.New("ads: rpc declaration params truncated")
		}
		out := make([]RpcParamInfo, n)
		for i := range out {
			dt, err := u32()
			if err != nil {
				return nil, err
			}
			sz, err := u32()
			if err != nil {
				return nil, err
			}
			out[i] = RpcParamInfo{DataType: dt, Size: int(sz)}
		}
		return out, nil
	}
	var err error
	if m.Ret.DataType, err = u32(); err != nil {
		return RpcMethodInfo{}, err
	}
	rs, err := u32()
	if err != nil {
		return RpcMethodInfo{}, err
	}
	m.Ret.Size = int(rs)
	n, err := u32()
	if err != nil {
		return RpcMethodInfo{}, err
	}
	if m.In, err = params(n); err != nil {
		return RpcMethodInfo{}, err
	}
	no, err := u32()
	if err != nil {
		return RpcMethodInfo{}, err
	}
	if m.Out, err = params(no); err != nil {
		return RpcMethodInfo{}, err
	}
	return m, nil
}
