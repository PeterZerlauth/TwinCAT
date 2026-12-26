package client

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// RPC method invocation: declarations are learned
// via 0xF00E; the call rides 0xF00D (CmdReadWrite).

// rpcInfoReadSize is the read size requested for
// method-info queries (0xF00E).
const rpcInfoReadSize = 1 << 16

// rpcCallReadSize is the read size for method
// invocations (0xF00D); responses are self-delimiting.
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

// InvokeRpcMethod invokes the named method on the RPC
// object at symbolPath; declarations are cached.
func (c *Client) InvokeRpcMethod(symbolPath, methodName string, in ...any) (any, []any, error) {
	if _, err := c.target(); err != nil {
		return nil, nil, err
	}
	if symbolPath == "" {
		return nil, nil, fmt.Errorf("client: InvokeRpcMethod: empty symbol path")
	}
	if methodName == "" {
		return nil, nil, fmt.Errorf("client: InvokeRpcMethod: empty method name")
	}
	key := rpcKey{path: symbolPath, method: methodName}
	info, err := c.rpcInfoFor(key)
	if err != nil {
		return nil, nil, err
	}
	if len(in) != len(info.in) {
		return nil, nil, fmt.Errorf("client: InvokeRpcMethod %s.%s: %d input parameters declared, %d given",
			symbolPath, methodName, len(info.in), len(in))
	}
	args := make([][]byte, len(in))
	for i, v := range in {
		args[i], err = ads.RpcEncodeParam(info.in[i].dataType, info.in[i].size, v)
		if err != nil {
			return nil, nil, fmt.Errorf("client: InvokeRpcMethod %s.%s: argument %d: %w",
				symbolPath, methodName, i, err)
		}
	}
	var writeData []byte
	writeData = append(writeData, symbolPath...)
	writeData = append(writeData, 0)
	writeData = append(writeData, methodName...)
	writeData = append(writeData, 0)
	writeData = appendU32(writeData, uint32(len(args)))
	for _, a := range args {
		writeData = appendU32(writeData, uint32(len(a)))
		writeData = append(writeData, a...)
	}
	data, err := c.ReadWrite(ads.IGrpRpcCall, 0, rpcCallReadSize, writeData)
	if err != nil {
		if errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateRpcInfo(key)
		}
		return nil, nil, err
	}
	ret, out, err := parseRpcResponse(data, info)
	if err != nil {
		return nil, nil, fmt.Errorf("client: InvokeRpcMethod %s.%s: %w", symbolPath, methodName, err)
	}
	return ret, out, nil
}

// rpcInfoFor returns a method's cached parameter
// declarations, querying 0xF00E when missing.
func (c *Client) rpcInfoFor(key rpcKey) (*rpcMethodInfo, error) {
	c.cacheMu.Lock()
	info, ok := c.rpcInfo[key]
	c.cacheMu.Unlock()
	if ok {
		return info, nil
	}
	dst, err := c.target()
	if err != nil {
		return nil, err
	}
	req := ads.ReadRequest{IGroup: ads.IGrpRpcMethodInfo, Size: rpcInfoReadSize}
	payload := append(req.Encode(), key.path...)
	payload = append(payload, 0)
	payload = append(payload, key.method...)
	payload = append(payload, 0)
	_, respPayload, err := c.request(dst, ads.CmdRead, payload)
	if err != nil {
		return nil, err
	}
	rr, err := ads.ParseReadResponse(respPayload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		if rr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateRpcInfo(key)
		}
		return nil, ads.Check(rr.Result, "client.InvokeRpcMethod")
	}
	info, err = parseRpcMethodInfo(rr.Data)
	if err != nil {
		return nil, err
	}
	c.cacheMu.Lock()
	c.rpcInfo[key] = info
	c.cacheMu.Unlock()
	return info, nil
}

// invalidateRpcInfo drops the cached declaration
// of one method.
func (c *Client) invalidateRpcInfo(key rpcKey) {
	c.cacheMu.Lock()
	delete(c.rpcInfo, key)
	c.cacheMu.Unlock()
}

// parseRpcMethodInfo parses a 0xF00E response of
// counts and (dataType, size) pairs, u32 LE.
func parseRpcMethodInfo(b []byte) (*rpcMethodInfo, error) {
	r := rpcReader{b: b}
	info := &rpcMethodInfo{}
	retDT, err := r.u32()
	if err != nil {
		return nil, err
	}
	retSize, err := r.u32()
	if err != nil {
		return nil, err
	}
	info.ret = rpcParamInfo{dataType: retDT, size: int(retSize)}
	inCount, err := r.u32()
	if err != nil {
		return nil, err
	}
	if err := r.checkCount(inCount); err != nil {
		return nil, err
	}
	info.in = make([]rpcParamInfo, 0, inCount)
	for i := uint32(0); i < inCount; i++ {
		p, err := r.param()
		if err != nil {
			return nil, fmt.Errorf("input %d: %w", i, err)
		}
		info.in = append(info.in, p)
	}
	outCount, err := r.u32()
	if err != nil {
		return nil, err
	}
	if err := r.checkCount(outCount); err != nil {
		return nil, err
	}
	info.out = make([]rpcParamInfo, 0, outCount)
	for i := uint32(0); i < outCount; i++ {
		p, err := r.param()
		if err != nil {
			return nil, fmt.Errorf("output %d: %w", i, err)
		}
		info.out = append(info.out, p)
	}
	if !r.done() {
		return nil, fmt.Errorf("client: rpc method info: %d trailing bytes", len(r.b))
	}
	return info, nil
}

// parseRpcResponse parses a 0xF00D response —
// {retLen, ret, outCount, outs} — by declared types.
func parseRpcResponse(b []byte, info *rpcMethodInfo) (any, []any, error) {
	r := rpcReader{b: b}
	retLen, err := r.u32()
	if err != nil {
		return nil, nil, err
	}
	retBytes, err := r.take(retLen)
	if err != nil {
		return nil, nil, fmt.Errorf("return value: %w", err)
	}
	var ret any
	if info.ret.dataType != ads.DTVoid {
		ret, err = ads.RpcDecodeParam(info.ret.dataType, retBytes)
		if err != nil {
			return nil, nil, fmt.Errorf("return value: %w", err)
		}
	}
	outCount, err := r.u32()
	if err != nil {
		return nil, nil, err
	}
	if outCount != uint32(len(info.out)) {
		return nil, nil, fmt.Errorf("%d OUT parameters declared, server sent %d", len(info.out), outCount)
	}
	out := make([]any, 0, outCount)
	for i := uint32(0); i < outCount; i++ {
		n, err := r.u32()
		if err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
		ob, err := r.take(n)
		if err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
		v, err := ads.RpcDecodeParam(info.out[i].dataType, ob)
		if err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
		out = append(out, v)
	}
	if !r.done() {
		return nil, nil, fmt.Errorf("%d trailing bytes", len(r.b))
	}
	return ret, out, nil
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

// checkCount rejects an element count too large for
// the payload, so a corrupt count cannot over-allocate.
func (r *rpcReader) checkCount(n uint32) error {
	if uint64(n)*8 > uint64(len(r.b)) {
		return fmt.Errorf("client: rpc response: element count %d exceeds remaining %d bytes", n, len(r.b))
	}
	return nil
}

// param reads one (dataType, size) declaration pair.
func (r *rpcReader) param() (rpcParamInfo, error) {
	dt, err := r.u32()
	if err != nil {
		return rpcParamInfo{}, err
	}
	sz, err := r.u32()
	if err != nil {
		return rpcParamInfo{}, err
	}
	return rpcParamInfo{dataType: dt, size: int(sz)}, nil
}

// done reports whether the payload is fully consumed.
func (r *rpcReader) done() bool { return len(r.b) == 0 }

// appendU32 appends v little-endian to b.
func appendU32(b []byte, v uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	return append(b, tmp[:]...)
}
