// End-to-end RPC tests: the Go client invokes methods the Go server
// registered, through the Go router over real TCP (client_test.go fixtures).
package integration

import (
	"errors"
	"fmt"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
)

// rpcServer extends the fixed integration layout with the BIGTYPE symbol
// the RPC methods attach to (a real runtime resolves the symbol path
// first, so the table entry is the object's stand-in) and registers one
// method with mixed parameter types.
func rpcServer(t *testing.T, s *server.Server) {
	t.Helper()
	if _, err := s.Table().Add("MAIN.calc", ads.DTBigType, make([]byte, 8), true); err != nil {
		t.Fatalf("Add MAIN.calc: %v", err)
	}
	if err := s.RegisterRpcMethod(server.RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Sum",
		In: []server.RpcParam{
			{Name: "a", DataType: ads.DTDInt},
			{Name: "b", DataType: ads.DTDInt},
		},
		Ret: server.RpcParam{DataType: ads.DTDInt},
		Invoke: func(in []any) (any, []any, error) {
			return in[0].(int32) + in[1].(int32), nil, nil
		},
	}); err != nil {
		t.Fatalf("register Sum: %v", err)
	}
	if err := s.RegisterRpcMethod(server.RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Format",
		In: []server.RpcParam{
			{Name: "label", DataType: ads.DTString, Size: 8},
		},
		Ret: server.RpcParam{DataType: ads.DTWString, Size: 16},
		Out: []server.RpcParam{
			{Name: "length", DataType: ads.DTWord},
		},
		Invoke: func(in []any) (any, []any, error) {
			label, ok := in[0].(string)
			if !ok {
				return nil, nil, fmt.Errorf("label: got %T", in[0])
			}
			res := fmt.Sprintf("%s!", label)
			return res, []any{uint16(len(res))}, nil
		},
	}); err != nil {
		t.Fatalf("register Format: %v", err)
	}
}

func TestClientRpcRoundTrip(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	rpcServer(t, s)
	c := newTestClient(t, r)

	// Fixed types: the client encodes int32 arguments, the server's
	// declaration drives the encoding, the return comes back decoded.
	ret, out, err := c.InvokeRpcMethod("MAIN.calc", "Sum", int32(3), int32(4))
	if err != nil {
		t.Fatalf("Sum: %v", err)
	}
	if ret != int32(7) {
		t.Errorf("Sum ret = %v (%T), want int32(7)", ret, ret)
	}
	if len(out) != 0 {
		t.Errorf("Sum out = %v, want empty", out)
	}

	// The declaration cache serves the second call without a new query.
	ret, _, err = c.InvokeRpcMethod("MAIN.calc", "Sum", int32(-5), int32(5))
	if err != nil {
		t.Fatalf("second Sum: %v", err)
	}
	if ret != int32(0) {
		t.Errorf("second Sum ret = %v, want int32(0)", ret)
	}

	// Variable-size types: a STRING argument, a WSTRING return and a WORD
	// OUT parameter round-trip through the real wire.
	ret, out, err = c.InvokeRpcMethod("MAIN.calc", "Format", "hi")
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	if ret != "hi!" {
		t.Errorf("Format ret = %q, want %q", ret, "hi!")
	}
	if len(out) != 1 || out[0] != uint16(3) {
		t.Errorf("Format out = %v, want [uint16(3)]", out)
	}
}

func TestClientRpcErrors(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	rpcServer(t, s)
	c := newTestClient(t, r)

	// Unknown method: the server answers ErrSymbolNotFound for both the
	// declaration query and the call.
	_, _, err := c.InvokeRpcMethod("MAIN.calc", "Nope")
	if !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("unknown method: error = %v, want ErrSymbolNotFound", err)
	}
	// Unknown symbol path.
	_, _, err = c.InvokeRpcMethod("MAIN.nope", "Sum", int32(1), int32(2))
	if !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("unknown symbol: error = %v, want ErrSymbolNotFound", err)
	}
	// Wrong argument count fails client-side against the cached declaration.
	if _, _, err := c.InvokeRpcMethod("MAIN.calc", "Sum", int32(1)); err == nil {
		t.Errorf("arg count mismatch: want error")
	}
	// A STRING argument that does not fit the declared PLC buffer fails
	// client-side before any wire traffic.
	if _, _, err := c.InvokeRpcMethod("MAIN.calc", "Format", "toolong-string"); err == nil {
		t.Errorf("string overflow: want error")
	}
}
