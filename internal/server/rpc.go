package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// RPC invocation is a server-defined wire convention.
// Calls ride 0xF011; declarations ride 0xF012.

// rpcParam declares one RPC method parameter.
// Name is docs-only; the wire carries type and size.
type rpcParam struct {
	Name     string
	DataType uint32
	Size     int
}

// rpcMethod is one server-exposed RPC method.
// Invoke runs it; errors' ads codes reach the client.
type rpcMethod struct {
	SymbolPath string
	MethodName string
	In         []rpcParam
	Ret        rpcParam
	Out        []rpcParam
	Invoke     func(in []any) (ret any, out []any, err error)
}

// rpcKey identifies a registered RPC method.
type rpcKey struct {
	path   string
	method string
}

// registerRpcMethod registers a validated RPC method.
// The symbol must exist; duplicates are rejected.
func (s *Server) registerRpcMethod(m rpcMethod) error {
	if m.SymbolPath == "" {
		return symError(ads.ErrDeviceInvalidParam.Code, "register rpc: empty symbol path")
	}
	if m.MethodName == "" {
		return symError(ads.ErrDeviceInvalidParam.Code, "register rpc: empty method name")
	}
	if m.Invoke == nil {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s.%s: nil Invoke", m.SymbolPath, m.MethodName))
	}
	// The method's symbol must exist in the table.
	if _, err := s.table.Get(m.SymbolPath); err != nil {
		return err
	}
	if err := validateRpcParam("return", m.Ret, true); err != nil {
		return err
	}
	for i, p := range m.In {
		if err := validateRpcParam(fmt.Sprintf("input %d", i), p, false); err != nil {
			return err
		}
	}
	for i, p := range m.Out {
		if err := validateRpcParam(fmt.Sprintf("output %d", i), p, false); err != nil {
			return err
		}
	}
	key := rpcKey{path: m.SymbolPath, method: m.MethodName}
	s.rpcMu.Lock()
	defer s.rpcMu.Unlock()
	if _, exists := s.rpcMethods[key]; exists {
		return symError(ads.ErrDeviceExists.Code,
			fmt.Sprintf("register rpc %s.%s", m.SymbolPath, m.MethodName))
	}
	s.rpcMethods[key] = &rpcMethod{
		SymbolPath: m.SymbolPath,
		MethodName: m.MethodName,
		In:         cloneRpcParams(m.In),
		Ret:        m.Ret,
		Out:        cloneRpcParams(m.Out),
		Invoke:     m.Invoke,
	}
	return nil
}

// cloneRpcParams deep-copies a parameter slice.
func cloneRpcParams(in []rpcParam) []rpcParam {
	if in == nil {
		return nil
	}
	return append(make([]rpcParam, 0, len(in)), in...)
}

// validateRpcParam checks one declared parameter.
// allowVoid permits VOID as a return type only.
func validateRpcParam(what string, p rpcParam, allowVoid bool) error {
	if allowVoid && p.DataType == ads.VOID {
		return nil
	}
	if p.DataType == ads.VOID {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s: VOID is only valid as the return type", what))
	}
	size, ok := typeSize(p.DataType)
	if ok {
		if p.Size != 0 && p.Size != size {
			return symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("register rpc %s: %s is fixed at %d bytes, size %d declared",
					what, ads.DataTypeName(p.DataType), size, p.Size))
		}
		return nil
	}
	vs, ok := variableSize(p.DataType, p.Size)
	if !ok {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s: unsupported data type 0x%X or invalid size %d",
				what, p.DataType, p.Size))
	}
	if p.Size != vs {
		// Unreachable: variableSize rejects bad sizes
		// before this; kept for symmetry.
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s: invalid size %d for data type 0x%X", what, p.Size, p.DataType))
	}
	return nil
}

// lookupRpcMethod returns the method, or nil.
func (s *Server) lookupRpcMethod(path, method string) *rpcMethod {
	s.rpcMu.Lock()
	defer s.rpcMu.Unlock()
	return s.rpcMethods[rpcKey{path: path, method: method}]
}

// rpcMethodInfo serves the 0xF012 declarations.
// They let a client encode its arguments.
func (s *Server) rpcMethodInfo(tail []byte, size uint32) ([]byte, error) {
	path, rest, err := splitRpcNames(tail)
	if err != nil {
		return nil, err
	}
	method, _, err := splitRpcNames(rest)
	if err != nil {
		return nil, err
	}
	m := s.lookupRpcMethod(path, method)
	if m == nil {
		return nil, symError(ads.ErrSymbolNotFound.Code,
			fmt.Sprintf("rpc info %s.%s", path, method))
	}
	// The symbol must exist, matching the call path.
	if _, err := s.table.Get(path); err != nil {
		return nil, err
	}
	decl := ads.RpcMethodInfo{
		Ret: ads.RpcParamInfo{DataType: m.Ret.DataType, Size: rpcParamWireSize(m.Ret)},
		In:  make([]ads.RpcParamInfo, 0, len(m.In)),
		Out: make([]ads.RpcParamInfo, 0, len(m.Out)),
	}
	for _, p := range m.In {
		decl.In = append(decl.In, ads.RpcParamInfo{DataType: p.DataType, Size: rpcParamWireSize(p)})
	}
	for _, p := range m.Out {
		decl.Out = append(decl.Out, ads.RpcParamInfo{DataType: p.DataType, Size: rpcParamWireSize(p)})
	}
	return clampRead(ads.EncodeRpcMethodInfo(decl), size), nil
}

// rpcParamWireSize reports a parameter's wire size.
func rpcParamWireSize(p rpcParam) int {
	if n, ok := typeSize(p.DataType); ok {
		return n
	}
	return p.Size
}

// rpcCall serves 0xF011: invoke one RPC method.
// Args ride the write data; results the read data.
func (s *Server) rpcCall(req ads.ReadWriteRequest) ([]byte, error) {
	path, rest, err := splitRpcNames(req.WriteData)
	if err != nil {
		return nil, err
	}
	method, argData, err := splitRpcNames(rest)
	if err != nil {
		return nil, err
	}
	m := s.lookupRpcMethod(path, method)
	if m == nil {
		return nil, symError(ads.ErrSymbolNotFound.Code,
			fmt.Sprintf("rpc call %s.%s", path, method))
	}
	// The symbol must exist before the method runs.
	if _, err := s.table.Get(path); err != nil {
		return nil, err
	}
	args, err := splitRpcArgs(argData)
	if err != nil {
		return nil, err
	}
	if len(args) != len(m.In) {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("rpc call %s.%s: %d input parameters declared, %d sent",
				path, method, len(m.In), len(args)))
	}
	in := make([]any, len(args))
	for i, a := range args {
		v, err := ads.RpcDecodeParam(m.In[i].DataType, a)
		if err != nil {
			return nil, symError(ads.ErrInvalidData.Code,
				fmt.Sprintf("rpc call %s.%s: argument %d: %s", path, method, i, err))
		}
		in[i] = v
	}
	ret, out, callErr := m.Invoke(in)
	if callErr != nil {
		// An *ads.Error's code reaches the client;
		// anything else reports as a device error.
		var ae *ads.Error
		if errors.As(callErr, &ae) {
			return nil, callErr
		}
		return nil, symError(ads.ErrDeviceError.Code,
			fmt.Sprintf("rpc call %s.%s: %s", path, method, callErr))
	}
	if len(out) != len(m.Out) {
		return nil, symError(ads.ErrDeviceError.Code,
			fmt.Sprintf("rpc call %s.%s: %d OUT parameters declared, method returned %d",
				path, method, len(m.Out), len(out)))
	}
	var b []byte
	var retBytes []byte
	if m.Ret.DataType != ads.VOID {
		retBytes, err = ads.RpcEncodeParam(m.Ret.DataType, m.Ret.Size, ret)
		if err != nil {
			return nil, symError(ads.ErrInvalidData.Code,
				fmt.Sprintf("rpc call %s.%s: return value: %s", path, method, err))
		}
	}
	b = appendU32(b, uint32(len(retBytes)))
	b = append(b, retBytes...)
	b = appendU32(b, uint32(len(m.Out)))
	for i, p := range m.Out {
		ob, err := ads.RpcEncodeParam(p.DataType, p.Size, out[i])
		if err != nil {
			return nil, symError(ads.ErrInvalidData.Code,
				fmt.Sprintf("rpc call %s.%s: output %d: %s", path, method, i, err))
		}
		b = appendU32(b, uint32(len(ob)))
		b = append(b, ob...)
	}
	// A structured response must fit the read
	// buffer whole; truncating corrupts framing.
	if uint32(len(b)) > req.ReadSize {
		return nil, symError(ads.ErrInvalidSize.Code,
			fmt.Sprintf("rpc call %s.%s: response %d bytes exceeds read size %d",
				path, method, len(b), req.ReadSize))
	}
	return b, nil
}

// splitRpcNames splits one NUL-terminated string
// off the front of b, with the remaining bytes.
func splitRpcNames(b []byte) (string, []byte, error) {
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return "", nil, symError(ads.ErrDeviceSyntax.Code,
			"rpc: payload missing NUL after a name")
	}
	name := string(b[:i])
	if name == "" {
		return "", nil, symError(ads.ErrDeviceInvalidParam.Code, "rpc: empty name")
	}
	return name, b[i+1:], nil
}

// splitRpcArgs parses the encoded argument list.
// Every length is bounds-checked against the payload.
func splitRpcArgs(b []byte) ([][]byte, error) {
	if len(b) < 4 {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "rpc: missing argument count")
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	args := make([][]byte, 0, count)
	for i := uint32(0); i < count; i++ {
		if len(b) < 4 {
			return nil, symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("rpc: argument %d length missing", i))
		}
		n := binary.LittleEndian.Uint32(b)
		b = b[4:]
		if uint32(len(b)) < n {
			return nil, symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("rpc: argument %d truncated (%d of %d bytes)", i, len(b), n))
		}
		args = append(args, b[:n])
		b = b[n:]
	}
	return args, nil
}

// appendU32 appends v little-endian to b.
func appendU32(b []byte, v uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	return append(b, tmp[:]...)
}
