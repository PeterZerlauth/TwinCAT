package symbol_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Round-trip: Encode then Parse preserves the declaration.
func TestRpcMethodInfoRoundTrip(t *testing.T) {
	m := symbol.RpcMethodInfo{
		Ret: symbol.RpcParamInfo{DataType: 0x03, Size: 4},
		In: []symbol.RpcParamInfo{
			{DataType: 0x11, Size: 1},
			{DataType: 0x04, Size: 8},
		},
		Out: []symbol.RpcParamInfo{{DataType: 0x03, Size: 4}},
	}
	got, err := symbol.ParseRpcMethodInfo(symbol.EncodeRpcMethodInfo(m))
	if err != nil {
		t.Fatalf("ParseRpcMethodInfo: %v", err)
	}
	if !reflect.DeepEqual(m, got) {
		t.Errorf("round-trip mismatch\n want %+v\n got  %+v", m, got)
	}
}

// Exact bytes: the 0xF012 wire layout is pinned.
func TestEncodeRpcMethodInfoBytes(t *testing.T) {
	m := symbol.RpcMethodInfo{
		Ret: symbol.RpcParamInfo{DataType: 0x03, Size: 4},
		In:  []symbol.RpcParamInfo{{DataType: 0x11, Size: 1}},
	}
	want := []byte{
		0x03, 0, 0, 0, // ret DataType
		0x04, 0, 0, 0, // ret Size
		0x01, 0, 0, 0, // inCount
		0x11, 0, 0, 0, // in[0] DataType
		0x01, 0, 0, 0, // in[0] Size
		0, 0, 0, 0, // outCount
	}
	if got := symbol.EncodeRpcMethodInfo(m); !bytes.Equal(want, got) {
		t.Errorf("bytes\n want % X\n got  % X", want, got)
	}
}

// Truncation: short buffers error, never panic.
func TestParseRpcMethodInfoTruncated(t *testing.T) {
	full := symbol.EncodeRpcMethodInfo(symbol.RpcMethodInfo{
		Ret: symbol.RpcParamInfo{DataType: 3, Size: 4},
		In:  []symbol.RpcParamInfo{{DataType: 0x11, Size: 1}},
	})
	if _, err := symbol.ParseRpcMethodInfo(full[:4]); err == nil {
		t.Error("short ret: want error")
	}
	if _, err := symbol.ParseRpcMethodInfo(full[:12]); err == nil {
		t.Error("short params: want error")
	}
}
