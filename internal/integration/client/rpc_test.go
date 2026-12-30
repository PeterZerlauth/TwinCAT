// End-to-end RPC tests: the client invokes methods
// registered on the Go server, over real TCP.
package integration

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// rpcServer adds the BIGTYPE symbol and two methods
// registered via RegisterRpc (scalars only).
func rpcServer(t *testing.T, s *server.Server) {
	t.Helper()
	if _, err := s.Table().Add("MAIN.calc", symbol.BIGTYPE, make([]byte, 8), true); err != nil {
		t.Fatalf("Add MAIN.calc: %v", err)
	}
	if err := server.RegisterRpc(s, "MAIN.calc", "Sum",
		func(a, b int32) int32 { return a + b }); err != nil {
		t.Fatalf("register Sum: %v", err)
	}
	if err := server.RegisterRpc(s, "MAIN.calc", "Scale",
		func(x float64, n int32) float64 { return x * float64(n) }); err != nil {
		t.Fatalf("register Scale: %v", err)
	}
}

// sumIn/sumOut carry the Sum method's parameters.
type sumIn struct {
	A, B int32
}

// sumOut carries the Sum return value.
type sumOut struct {
	Ret int32
}

func TestClientRpcRoundTrip(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	rpcServer(t, s)
	c := newTestClient(t, r)

	// Fixed types: int32 args encode, return decodes.
	in := sumIn{A: 3, B: 4}
	var out sumOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in, &out); err != nil {
		t.Fatalf("Sum: %v", err)
	}
	if out.Ret != int32(7) {
		t.Errorf("Sum ret = %v, want int32(7)", out.Ret)
	}

	// The declaration cache serves the second call.
	in2 := sumIn{A: -5, B: 5}
	var out2 sumOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in2, &out2); err != nil {
		t.Fatalf("second Sum: %v", err)
	}
	if out2.Ret != int32(0) {
		t.Errorf("second Sum ret = %v, want int32(0)", out2.Ret)
	}

	// Mixed types: float64 + int32 in, float64 out.
	type scaleIn struct {
		X float64
		N int32
	}
	type scaleOut struct {
		Ret float64
	}
	sin := scaleIn{X: 2.5, N: 4}
	var sout scaleOut
	if err := c.InvokeRpc("MAIN.calc", "Scale", &sin, &sout); err != nil {
		t.Fatalf("Scale: %v", err)
	}
	if sout.Ret != float64(10.0) {
		t.Errorf("Scale ret = %v, want float64(10.0)", sout.Ret)
	}
}

func TestClientRpcErrors(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	rpcServer(t, s)
	c := newTestClient(t, r)

	// Unknown method: server answers ErrSymbolNotFound.
	if err := c.InvokeRpc("MAIN.calc", "Nope", nil, nil); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("unknown method: error = %v, want ErrSymbolNotFound", err)
	}
	// Unknown symbol path.
	if err := c.InvokeRpc("MAIN.nope", "Sum", nil, nil); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("unknown symbol: error = %v, want ErrSymbolNotFound", err)
	}
	// Wrong field count fails client-side.
	type oneIn struct{ A int32 }
	var in oneIn
	var out sumOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in, &out); err == nil {
		t.Errorf("field count mismatch: want error")
	}
	// A field type mismatch fails client-side.
	type badIn struct{ A string }
	bin := badIn{A: "x"}
	if err := c.InvokeRpc("MAIN.calc", "Sum", &bin, &out); err == nil {
		t.Errorf("type mismatch: want error")
	}
}

// TestClientRpcStringRoundTrip: a fixed char-array
// method round-trips a Go string end to end.
func TestClientRpcStringRoundTrip(t *testing.T) {
	type Name80 [81]byte // STRING(80): 81 bytes = 80 chars + NUL
	greet := func(in Name80) Name80 {
		var out Name80
		name, err := symbol.DecodePlcString(in[:])
		if err != nil {
			return out
		}
		enc, err := symbol.EncodePlcString("hi "+name, len(out))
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
	if err := server.RegisterRpc(s, "MAIN.calc", "Greet", greet); err != nil {
		t.Fatalf("register Greet: %v", err)
	}
	c := newTestClient(t, r)

	type greetIn struct{ In string }
	type greetOut struct{ Ret string }
	in := greetIn{In: "Alice"}
	var out greetOut
	if err := c.InvokeRpc("MAIN.calc", "Greet", &in, &out); err != nil {
		t.Fatalf("Greet: %v", err)
	}
	if out.Ret != "hi Alice" {
		t.Errorf("Greet ret = %q, want %q", out.Ret, "hi Alice")
	}
}
