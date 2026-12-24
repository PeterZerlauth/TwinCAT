package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// RPC method invocation (phase 3, user priority 2026-12-22). The vendored
// AdsLib has no RPC support, so the wire format is a documented
// server-defined convention (like the name-based write 0xF004), grounded in
// TwinCAT ADS .NET's InvokeRpcMethod semantics: the client names a symbol
// path (the RPC-enabled object, e.g. MAIN.fbCalculator) and a method name
// (the PLC method carries {attribute 'TcRpcEnable'}), passes the method's
// VAR_INPUT arguments, and receives the return value plus any OUT
// parameters. All declared input parameters are required; method visibility
// does not affect external callability.
//
// Wire format (see ads/cmd.go IGrpRpcCall/IGrpRpcMethodInfo):
//
//	0xF00E (CmdRead): request = 12-byte header + NUL-terminated symbol path
//	  + NUL-terminated method name; response data = the parameter
//	  declarations {retDataType u32, retSize u32, inCount u32, per in
//	  (dataType, size) u32 pairs, outCount u32, per out (dataType, size)
//	  u32 pairs} so the client can encode its arguments.
//	0xF00D (CmdReadWrite): request write data = NUL-terminated symbol path
//	  + NUL-terminated method name + u32 arg count + per argument
//	  (u32 length, bytes); response read data = u32 return length + return
//	  bytes + u32 OUT count + per OUT (u32 length, bytes).
//
// Parameter values use the ads.RpcEncodeParam/RpcDecodeParam codec: fixed
// types carry their native wire image, STRING/WSTRING the NUL-terminated
// PLC buffer (the declaration's Size is the buffer), BIGTYPE the raw
// memory image.
//
// Fidelity to the PLC flow: the symbol the method belongs to must exist in
// the symbol table — a real TwinCAT runtime resolves the symbol path first
// (Find Symbol → Verify RPC Flag → Lookup Method) and fails with
// ErrSymbolNotFound when it does not. The TCCOMIFACEPTR symbol flag that
// marks RPC-enabled symbols on a real PLC is not enforced here (the
// registry is authoritative); enforcing it is future work.

// rpcParam declares one RPC method parameter: its name (documentation and
// error messages only — the wire carries types, not names) and its data
// type (an ads.DT* code). Size is the wire size for the variable-size types
// — the whole NUL-terminated PLC buffer for STRING/WSTRING (the buffer for
// STRING(size-1)/WSTRING(size/2-1)) and the memory image length for
// BIGTYPE — and must be 0 (or the type's fixed size) for every fixed-size
// type. DTVoid is only valid as a method's return type (no return value).
type rpcParam struct {
	Name     string
	DataType uint32
	Size     int
}

// rpcMethod is one server-exposed RPC method. SymbolPath names the RPC-
// enabled object the method belongs to (it must exist in the server's
// symbol table — see the fidelity note above); MethodName the method. In
// declares the required VAR_INPUT parameters, Ret the return value
// (DataType DTVoid = the method returns nothing), Out the OUT parameters.
// Invoke executes the method: in holds the decoded arguments (native Go
// values per ads.RpcDecodeParam), and it returns the return value, the OUT
// values (nil when there are none) and an error — an *ads.Error's code is
// written back to the client as the response Result, any other error as
// ErrDeviceError.
//
// Register with Server.registerRpcMethod before the server serves; the
// method table is not meant to change while requests are in flight.
type rpcMethod struct {
	SymbolPath string
	MethodName string
	In         []rpcParam
	Ret        rpcParam
	Out        []rpcParam
	Invoke     func(in []any) (ret any, out []any, err error)
}

// rpcKey identifies a registered method by symbol path and method name.
type rpcKey struct {
	path   string
	method string
}

// registerRpcMethod registers an RPC method. It validates the declaration
// (non-empty symbol path and method name, a non-nil Invoke, every parameter
// a supported data type with a sane size — variable-size types need their
// buffer size, fixed-size types must not declare a wrong one, DTVoid only
// as the return type), requires the symbol to exist in the table, and
// rejects a duplicate (symbol path, method name) with ErrDeviceExists. The
// parameter declarations are copied; later mutation of the argument never
// touches the registry.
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
	// The symbol the method belongs to must exist (fidelity: a real
	// runtime resolves the symbol path first).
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

// cloneRpcParams deep-copies a parameter slice so registry state cannot be
// mutated through the caller's slices.
func cloneRpcParams(in []rpcParam) []rpcParam {
	if in == nil {
		return nil
	}
	return append(make([]rpcParam, 0, len(in)), in...)
}

// validateRpcParam checks one declared parameter. allowVoid marks the
// method's return type, where DTVoid means "no return value"; input and
// output parameters must carry a real type. Variable-size types (STRING/
// WSTRING/BIGTYPE) need a valid buffer size; fixed-size types must declare
// 0 or their exact wire size.
func validateRpcParam(what string, p rpcParam, allowVoid bool) error {
	if allowVoid && p.DataType == ads.DTVoid {
		return nil
	}
	if p.DataType == ads.DTVoid {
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
		// variableSize returned the input size unchanged for every type it
		// accepts, so this only fires on a size it rejected — unreachable;
		// kept for symmetry with the fixed-size branch above.
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s: invalid size %d for data type 0x%X", what, p.Size, p.DataType))
	}
	return nil
}

// lookupRpcMethod returns the registered method for (path, method), or nil.
func (s *Server) lookupRpcMethod(path, method string) *rpcMethod {
	s.rpcMu.Lock()
	defer s.rpcMu.Unlock()
	return s.rpcMethods[rpcKey{path: path, method: method}]
}

// rpcMethodInfo serves index group 0xF00E (CmdRead): the parameter
// declarations of one registered method, so a client can encode its
// arguments without a priori knowledge. tail carries the NUL-terminated
// symbol path and method name after the request header.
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
	// The symbol must exist (the same rule as a call; registration
	// enforced it, a re-check keeps the two paths consistent).
	if _, err := s.table.Get(path); err != nil {
		return nil, err
	}
	b := make([]byte, 0, 8+8*(1+len(m.In)+len(m.Out)))
	b = appendU32(b, m.Ret.DataType)
	b = appendU32(b, uint32(rpcParamWireSize(m.Ret)))
	b = appendU32(b, uint32(len(m.In)))
	for _, p := range m.In {
		b = appendU32(b, p.DataType)
		b = appendU32(b, uint32(rpcParamWireSize(p)))
	}
	b = appendU32(b, uint32(len(m.Out)))
	for _, p := range m.Out {
		b = appendU32(b, p.DataType)
		b = appendU32(b, uint32(rpcParamWireSize(p)))
	}
	return clampRead(b, size), nil
}

// rpcParamWireSize reports the wire size a declared parameter occupies: the
// type's fixed size for fixed-size types, the declared buffer size for the
// variable-size ones.
func rpcParamWireSize(p rpcParam) int {
	if n, ok := typeSize(p.DataType); ok {
		return n
	}
	return p.Size
}

// rpcCall serves index group 0xF00D (CmdReadWrite): invoke one registered
// RPC method. The write data carries the symbol path, the method name and
// the encoded input arguments; the read data carries the return value and
// the OUT parameters (see the wire-format note at the top of the file).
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
	// The symbol must exist — a real runtime resolves it first and fails
	// with ErrSymbolNotFound when it does not.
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
		// An *ads.Error from the method carries its code to the client;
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
	if m.Ret.DataType != ads.DTVoid {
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
	// A structured response must fit the client's read buffer whole:
	// truncating it would corrupt the length-prefixed framing (the built-in
	// index groups clamp silently because their payloads are opaque).
	if uint32(len(b)) > req.ReadSize {
		return nil, symError(ads.ErrInvalidSize.Code,
			fmt.Sprintf("rpc call %s.%s: response %d bytes exceeds read size %d",
				path, method, len(b), req.ReadSize))
	}
	return b, nil
}

// splitRpcNames splits one NUL-terminated string off the front of b and
// returns it with the remaining bytes. An empty string is a bad payload,
// not a missing symbol (the same rule as symbolName).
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

// splitRpcArgs parses the argument list behind the method name: a u32 count
// followed by that many (u32 length, bytes) entries. Every length is
// bounds-checked against the payload.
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
