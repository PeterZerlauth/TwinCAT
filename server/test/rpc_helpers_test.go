package server_test

import (
	"testing"
)

// rpcResult reads the Result code of a response.
// Mirror of the internal rpc_test.go helper.
func rpcResult(t *testing.T, resp []byte) uint32 {
	t.Helper()
	if len(resp) < 4 {
		t.Fatalf("response too short: %x", resp)
	}
	return u32At(resp, 0)
}

// rpcRespData extracts the read data of a response.
// Mirror of the internal rpc_test.go helper.
func rpcRespData(t *testing.T, resp []byte) []byte {
	t.Helper()
	if code := rpcResult(t, resp); code != 0 {
		t.Fatalf("result = 0x%X, want 0", code)
	}
	n := u32At(resp, 4)
	if int(n) != len(resp)-8 {
		t.Fatalf("ReadLength = %d, data carries %d bytes", n, len(resp)-8)
	}
	return resp[8:]
}
