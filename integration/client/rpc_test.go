// End-to-end RPC tests: the Go client invokes methods the Go server
// registered, through the Go router over real TCP (client_test.go fixtures).
package integration

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
)

// rpcServer extends the fixed integration layout with the BIGTYPE symbol
// the RPC methods attach to (a real runtime resolves the symbol path
// first, so the table entry is the object's stand-in) and registers two
// methods through the public RegisterRpc2 API — the only registration
// surface, so both use fixed-size scalar types (RegisterRpc2 maps Go
// types to ADS types and rejects string/OUT, which stay covered by the
// internal server tests).
func rpcServer(t *testing.T, s *server.Server) {
	t.Helper()
	if _, err := s.Table().Add("MAIN.calc", ads.DTBigType, make([]byte, 8), true); err != nil {
		t.Fatalf("Add MAIN.calc: %v", err)
	}
	if err := server.RegisterRpc2(s, "MAIN.calc", "Sum",
		func(a, b int32) int32 { return a + b }); err != nil {
		t.Fatalf("register Sum: %v", err)
	}
	if err := server.RegisterRpc2(s, "MAIN.calc", "Scale",
		func(x float64, n int32) float64 { return x * float64(n) }); err != nil {
		t.Fatalf("register Scale: %v", err)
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

	// Mixed fixed types: float64 + int32 arguments and a float64 return
	// round-trip through the real wire, driven by RegisterRpc2's mapping.
	ret, out, err = c.InvokeRpcMethod("MAIN.calc", "Scale", 2.5, int32(4))
	if err != nil {
		t.Fatalf("Scale: %v", err)
	}
	if ret != float64(10.0) {
		t.Errorf("Scale ret = %v (%T), want float64(10.0)", ret, ret)
	}
	if len(out) != 0 {
		t.Errorf("Scale out = %v, want empty", out)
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
	// An argument whose Go type does not match the declared parameter type
	// fails client-side before any wire traffic.
	if _, _, err := c.InvokeRpcMethod("MAIN.calc", "Scale", "not-a-number", int32(4)); err == nil {
		t.Errorf("type mismatch: want error")
	}
}

// TestClientRpcStringRoundTrip proves a fixed char-array RPC method works
// end to end: the handler takes and returns a [81]byte (ADS STRING(80),
// 81 bytes = 80 chars + NUL), the client encodes a Go string argument into
// the 0xF00E-declared buffer, and the decoded return comes back a Go string.
func TestClientRpcStringRoundTrip(t *testing.T) {
	type Name80 [81]byte // STRING(80): 81 bytes = 80 chars + NUL
	greet := func(in Name80) Name80 {
		var out Name80
		name, err := ads.DecodePlcString(in[:])
		if err != nil {
			return out
		}
		enc, err := ads.EncodePlcString("hi "+name, len(out))
		if err != nil {
			return out
		}
		copy(out[:], enc)
		return out
	}

	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	rpcServer(t, s)
	if err := server.RegisterRpc2(s, "MAIN.calc", "Greet", greet); err != nil {
		t.Fatalf("register Greet: %v", err)
	}
	c := newTestClient(t, r)

	ret, out, err := c.InvokeRpcMethod("MAIN.calc", "Greet", "Alice")
	if err != nil {
		t.Fatalf("Greet: %v", err)
	}
	if ret != "hi Alice" {
		t.Errorf("Greet ret = %v (%T), want \"hi Alice\"", ret, ret)
	}
	if len(out) != 0 {
		t.Errorf("Greet out = %v, want empty", out)
	}
}
