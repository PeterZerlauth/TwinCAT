package client

import (
	"encoding/binary"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// RPC method invocation: declarations are learned
// via 0xF012; the call rides 0xF011 (CmdReadWrite).

// rpcInfoReadSize is the read size requested for
// method-info queries (0xF012).
const rpcInfoReadSize = 1 << 16

// rpcCallReadSize is the read size for method
// invocations (0xF011); responses are self-delimiting.
const rpcCallReadSize = 1 << 16

// rpcParamInfo is the cached declaration of one RPC
// parameter: data type and buffer size.
type rpcParamInfo struct {
	dataType uint32
	size     int
}

// rpcMethodInfo caches one RPC method's declaration.
type rpcMethodInfo struct {
	ret rpcParamInfo
	in  []rpcParamInfo
	out []rpcParamInfo
}

// rpcKey identifies a method by path and name.
type rpcKey struct {
	path   string
	method string
}

// rpcInfoFor returns a method's cached parameter
// declarations, querying 0xF012 when missing.
func (c *Client) rpcInfoFor(key rpcKey) (*rpcMethodInfo, error) {
	c.stateMu.Lock()
	info, ok := c.rpcInfo[key]
	c.stateMu.Unlock()
	if ok {
		return info, nil
	}
	req := ads.ReadRequest{IGroup: ads.IGrpRpcMethodInfo, Size: rpcInfoReadSize}
	payload := append(req.Encode(), key.path...)
	payload = append(payload, 0)
	payload = append(payload, key.method...)
	payload = append(payload, 0)
	_, respPayload, err := c.request(ads.CmdRead, payload)
	if err != nil {
		return nil, err
	}
	rr, err := ads.ParseReadResponse(respPayload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		if rr.Result == ads.ErrSymbolNotFound.Code {
			c.invalidateRpcInfo(key)
		}
		return nil, ads.Check(rr.Result, "client.InvokeRpc")
	}
	info, err = parseRpcMethodInfo(rr.Data)
	if err != nil {
		return nil, err
	}
	c.stateMu.Lock()
	c.rpcInfo[key] = info
	c.stateMu.Unlock()
	return info, nil
}

// invalidateRpcInfo drops the cached declaration
// of one method.
func (c *Client) invalidateRpcInfo(key rpcKey) {
	c.stateMu.Lock()
	delete(c.rpcInfo, key)
	c.stateMu.Unlock()
}

// parseRpcMethodInfo parses the 0xF012 declaration
// via the shared ads codec.
func parseRpcMethodInfo(b []byte) (*rpcMethodInfo, error) {
	m, err := ads.ParseRpcMethodInfo(b)
	if err != nil {
		return nil, err
	}
	info := &rpcMethodInfo{
		ret: rpcParamInfo{dataType: m.Ret.DataType, size: m.Ret.Size},
		in:  make([]rpcParamInfo, 0, len(m.In)),
		out: make([]rpcParamInfo, 0, len(m.Out)),
	}
	for _, p := range m.In {
		info.in = append(info.in, rpcParamInfo{dataType: p.DataType, size: p.Size})
	}
	for _, p := range m.Out {
		info.out = append(info.out, rpcParamInfo{dataType: p.DataType, size: p.Size})
	}
	return info, nil
}

// parseRpcSegments splits a 0xF011 response into
// raw return and OUT byte segments.
func parseRpcSegments(b []byte, info *rpcMethodInfo) ([]byte, [][]byte, error) {
	r := rpcReader{b: b}
	retLen, err := r.u32()
	if err != nil {
		return nil, nil, err
	}
	retBytes, err := r.take(retLen)
	if err != nil {
		return nil, nil, fmt.Errorf("return value: %w", err)
	}
	outCount, err := r.u32()
	if err != nil {
		return nil, nil, err
	}
	if outCount != uint32(len(info.out)) {
		return nil, nil, fmt.Errorf("%d OUT parameters declared, server sent %d", len(info.out), outCount)
	}
	outs := make([][]byte, 0, outCount)
	for i := uint32(0); i < outCount; i++ {
		n, err := r.u32()
		if err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
		ob, err := r.take(n)
		if err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
		outs = append(outs, ob)
	}
	if !r.done() {
		return nil, nil, fmt.Errorf("%d trailing bytes", len(r.b))
	}
	return retBytes, outs, nil
}

// rpcReader walks a length-prefixed response
// payload, bounds-checking every read.
type rpcReader struct {
	b []byte
}

// u32 reads the next little-endian u32.
func (r *rpcReader) u32() (uint32, error) {
	v, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(v), nil
}

// take consumes the next n bytes, bounds-checked.
func (r *rpcReader) take(n uint32) ([]byte, error) {
	if uint64(n) > uint64(len(r.b)) {
		return nil, fmt.Errorf("client: rpc response truncated (need %d bytes, %d left)", n, len(r.b))
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v, nil
}

// done reports whether the payload is fully consumed.
func (r *rpcReader) done() bool { return len(r.b) == 0 }

// buildRpcCall assembles the 0xF011 write payload:
// path, method, then length-prefixed arguments.
func buildRpcCall(symbolPath, methodName string, args [][]byte) []byte {
	var b []byte
	b = append(b, symbolPath...)
	b = append(b, 0)
	b = append(b, methodName...)
	b = append(b, 0)
	b = appendU32(b, uint32(len(args)))
	for _, a := range args {
		b = appendU32(b, uint32(len(a)))
		b = append(b, a...)
	}
	return b
}

// appendU32 appends v little-endian to b.
func appendU32(b []byte, v uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	return append(b, tmp[:]...)
}
