//go:build realtc

package realtc

import (
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// TestRpcMethod: TC3 method call via InvokeRpcMethod;
// opt-in via REALTC_RPC (+ REALTC_RPC_METHOD).
func TestRpcMethod(t *testing.T) {
	if !envSet("REALTC_RPC") {
		t.Skip("set REALTC_RPC + REALTC_RPC_METHOD to run")
	}
	method := os.Getenv("REALTC_RPC_METHOD")
	if method == "" {
		t.Skip("set REALTC_RPC_METHOD to run")
	}
	c := connect(t)
	if err := c.InvokeRpcMethod(testSymbol(), method, nil, nil); err != nil {
		t.Fatalf("InvokeRpcMethod: %v", err)
	}
	rpcCounter(t, c)
	t.Logf("RPC %s#%s ok", testSymbol(), method)
}

// rpcCounter reads REALTC_RPC_COUNTER (a DINT the method
// bumps) to prove the call actually ran.
func rpcCounter(t *testing.T, c *client.Client) {
	t.Helper()
	name := os.Getenv("REALTC_RPC_COUNTER")
	if name == "" {
		return
	}
	v, err := c.ReadAny(name)
	if err != nil {
		t.Fatalf("ReadAny(%s): %v", name, err)
	}
	n, ok := v.(int32)
	if !ok || n == 0 {
		t.Fatalf("%s: got %v (%T), want a non-zero DINT", name, v, v)
	}
	t.Logf("%s = %d after the call", name, n)
}

// addIn/addOut mirror FB_RealtcRpc.M_Add's declaration.
type addIn struct{ A, B int32 }
type addOut struct{ Sum int32 }

// TestRpcMethodAdd: M_Add(20,22) must return 42; opt-in via
// REALTC_RPC_ADD (instance: REALTC_RPC_ADD_SYM, method:
// REALTC_RPC_ADD_METHOD, default M_Add).
func TestRpcMethodAdd(t *testing.T) {
	if !envSet("REALTC_RPC_ADD") {
		t.Skip("set REALTC_RPC_ADD=1 to run")
	}
	c := connect(t)
	fb := env("REALTC_RPC_ADD_SYM", "MAIN.fbRpc")
	method := env("REALTC_RPC_ADD_METHOD", "M_Add")
	in := addIn{A: 20, B: 22}
	var out addOut
	if err := c.InvokeRpcMethod(fb, method, &in, &out); err != nil {
		t.Fatalf("InvokeRpcMethod %s: %v", method, err)
	}
	if out.Sum != 42 {
		t.Fatalf("%s(20, 22): got %d, want 42", method, out.Sum)
	}
}

// TestStringIO: STRING round-trip via WriteAny/ReadAny;
// write-gated, symbol: REALTC_STRING (default MAIN.sText).
func TestStringIO(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	stringRoundTrip(t, c, env("REALTC_STRING", "MAIN.sText"), "plcclient")
}

// TestWStringIO: WSTRING round-trip via WriteAny/ReadAny;
// write-gated, symbol: REALTC_WSTRING (default MAIN.sWText).
func TestWStringIO(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	stringRoundTrip(t, c, env("REALTC_WSTRING", "MAIN.sWText"), "wide text")
}

// stringRoundTrip writes a string and reads it back.
func stringRoundTrip(t *testing.T, c *client.Client, name, want string) {
	t.Helper()
	if err := c.WriteAny(name, want); err != nil {
		t.Fatalf("WriteAny(%s): %v", name, err)
	}
	got, err := c.ReadAny(name)
	if err != nil {
		t.Fatalf("ReadAny(%s): %v", name, err)
	}
	s, ok := got.(string)
	if !ok {
		t.Fatalf("%s: got %T, want string", name, got)
	}
	if s != want {
		t.Fatalf("%s round-trip: got %q want %q", name, s, want)
	}
}

// TestFileService: open/write/read/close/delete; opt-in.
func TestFileService(t *testing.T) {
	if !envSet("REALTC_ALLOW_FILE") {
		t.Skip("set REALTC_ALLOW_FILE=1 to run")
	}
	c := connect(t)
	path := env("REALTC_FILE_PATH", `C:\TEMP\ads-go-conformance.bin`)
	data := []byte("ads-go-realtc-conformance")
	f, err := c.OpenFile(path,
		ads.FOpenWrite|ads.FOpenBinary|ads.FOpenOverwrite)
	if err != nil {
		t.Fatalf("OpenFile(%s): %v", path, err)
	}
	if err := f.Write(data); err != nil {
		t.Fatalf("File.Write: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("File.Close: %v", err)
	}
	f2, err := c.OpenFile(path, ads.FOpenRead|ads.FOpenBinary)
	if err != nil {
		t.Fatalf("OpenFile ro: %v", err)
	}
	got, err := f2.Read(uint32(len(data)))
	if err != nil {
		t.Fatalf("File.Read: %v", err)
	}
	if err := f2.Close(); err != nil {
		t.Fatalf("File.Close ro: %v", err)
	}
	if string(got) != string(data) {
		t.Fatalf("file roundtrip: got %q want %q", got, data)
	}
	if err := c.DeleteFile(path, 0); err != nil {
		t.Logf("DeleteFile: %v (leftover %s)", err, path)
	}
}

// TestFileFind: FindFirst/Find; opt-in.
func TestFileFind(t *testing.T) {
	if !envSet("REALTC_ALLOW_FILE") {
		t.Skip("set REALTC_ALLOW_FILE=1 to run")
	}
	c := connect(t)
	dir := env("REALTC_FILE_DIR", `C:\TEMP`)
	fd, err := c.FindFirst(dir)
	if err != nil {
		t.Fatalf("FindFirst(%s): %v", dir, err)
	}
	t.Logf("FindFirst: %s attrs=0x%08X dir=%v", fd.Name,
		fd.FileAttributes, fd.IsDirectory())
	var count int
	err = c.Find(dir, 1, func(e client.FindEntry) error {
		count++
		if count <= 5 {
			t.Logf("find: %s dir=%v", e.Path, e.Item.IsDirectory())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	t.Logf("Find returned %d entries", count)
}

// TestSetNumProc: 1200; opt-in.
func TestSetNumProc(t *testing.T) {
	if !envSet("REALTC_ALLOW_PROC") {
		t.Skip("set REALTC_ALLOW_PROC=1 to run")
	}
	c := connect(t)
	n, err := strconv.ParseUint(env("REALTC_NUMPROC", "0"), 10, 32)
	if err != nil {
		t.Fatalf("REALTC_NUMPROC: %v", err)
	}
	if err := c.SetNumProc(uint32(n)); err != nil {
		t.Fatalf("SetNumProc: %v", err)
	}
}

// TestStartProcess: 500; opt-in, spawns a real process.
func TestStartProcess(t *testing.T) {
	if !envSet("REALTC_ALLOW_PROC") || !envSet("REALTC_PROC_CMDLINE") {
		t.Skip("set REALTC_ALLOW_PROC=1 + REALTC_PROC_CMDLINE to run")
	}
	c := connect(t)
	cmdline := os.Getenv("REALTC_PROC_CMDLINE")
	parts := strings.SplitN(cmdline, " ", 2)
	app, args := parts[0], ""
	if len(parts) > 1 {
		args = parts[1]
	}
	if err := c.StartProcess(app, "", args, true); err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
}

// zeroValue returns a zero Go value for a data type.
func zeroValue(dt uint32, size int) any {
	switch dt {
	case symbol.BOOL:
		return false
	case symbol.REAL:
		return float32(0)
	case symbol.BYTE:
		return uint8(0)
	case symbol.WORD:
		return uint16(0)
	case symbol.DWORD:
		return uint32(0)
	case symbol.INT:
		return int16(0)
	case symbol.DINT:
		return int32(0)
	case symbol.LINT:
		return int64(0)
	case symbol.STRING:
		return strings.Repeat("A", size)
	case symbol.WSTRING:
		return strings.Repeat("A", size)
	}
	return nil
}

// parseFields parses "name:dt:size,..." specs.
func parseFields(spec string) ([]symbol.StructField, error) {
	if spec == "" {
		return nil, fmt.Errorf("empty spec")
	}
	var out []symbol.StructField
	for _, part := range strings.Split(spec, ",") {
		f := strings.Split(part, ":")
		if len(f) != 3 {
			return nil, fmt.Errorf("bad field %q", part)
		}
		dt, err := strconv.ParseUint(strings.TrimSpace(f[1]), 0, 32)
		if err != nil {
			return nil, err
		}
		size, err := strconv.Atoi(strings.TrimSpace(f[2]))
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(f[0])
		out = append(out, symbol.Field(name, uint32(dt),
			zeroValue(uint32(dt), size)))
	}
	return out, nil
}

// TestStructIO: Read + WriteStruct; opt-in.
func TestStructIO(t *testing.T) {
	if !envSet("REALTC_STRUCT") {
		t.Skip("set REALTC_STRUCT + REALTC_STRUCT_FIELDS to run")
	}
	c := connect(t)
	name := os.Getenv("REALTC_STRUCT")
	fields, err := parseFields(env("REALTC_STRUCT_FIELDS", ""))
	if err != nil {
		t.Fatalf("REALTC_STRUCT_FIELDS: %v", err)
	}
	vals, err := c.ReadStruct(name, fields...)
	if err != nil {
		t.Fatalf("ReadStruct: %v", err)
	}
	if len(vals) != len(fields) {
		t.Fatalf("ReadStruct returned %d values, want %d",
			len(vals), len(fields))
	}
	for i, v := range vals {
		t.Logf("field %s = %v", fields[i].Name, v)
	}
	if err := c.WriteStruct(name, fields...); err != nil {
		t.Fatalf("WriteStruct: %v", err)
	}
}

// TestStTestStruct: MAIN.stTest layout regression — TC3
// aligns DINT/BOOL/REAL to a 12-byte image (fix d09613d).
// Read runs unguarded; the write half needs REALTC_ALLOW_WRITE.
func TestStTestStruct(t *testing.T) {
	c := connect(t)
	name := env("REALTC_STTEST", "MAIN.stTest")
	fields := []symbol.StructField{
		symbol.Field("Counter", symbol.DINT, int32(7)),
		symbol.Field("Flag", symbol.BOOL, true),
		symbol.Field("Scale", symbol.REAL, float32(2.5)),
	}
	vals, err := c.ReadStruct(name, fields...)
	if err != nil {
		t.Fatalf("ReadStruct(%s): %v", name, err)
	}
	if len(vals) != 3 {
		t.Fatalf("ReadStruct: got %d values, want 3", len(vals))
	}
	t.Logf("%s: Counter=%v Flag=%v Scale=%v", name, vals[0], vals[1], vals[2])

	writeGuard(t)
	if err := c.WriteStruct(name, fields...); err != nil {
		t.Fatalf("WriteStruct(%s): %v", name, err)
	}
	back, err := c.ReadStruct(name, fields...)
	if err != nil {
		t.Fatalf("ReadStruct after write: %v", err)
	}
	want := []any{int32(7), true, float32(2.5)}
	if !reflect.DeepEqual(back, want) {
		t.Fatalf("struct round-trip: got %v, want %v", back, want)
	}
}

// TestArrayIO: Write + ReadArray; opt-in.
func TestArrayIO(t *testing.T) {
	if !envSet("REALTC_ARRAY") {
		t.Skip("set REALTC_ARRAY to run")
	}
	c := connect(t)
	name := os.Getenv("REALTC_ARRAY")
	elemDT, err := strconv.ParseUint(env("REALTC_ARRAY_DT", "3"), 10, 32)
	if err != nil {
		t.Fatalf("REALTC_ARRAY_DT: %v", err)
	}
	length, err := strconv.ParseUint(env("REALTC_ARRAY_LEN", "4"), 10, 32)
	if err != nil {
		t.Fatalf("REALTC_ARRAY_LEN: %v", err)
	}
	values := make([]any, length)
	for i := range values {
		values[i] = int32(i)
	}
	if err := c.WriteArray(name, uint32(elemDT), values); err != nil {
		t.Fatalf("WriteArray: %v", err)
	}
	got, err := c.ReadArray(name, uint32(elemDT))
	if err != nil {
		t.Fatalf("ReadArray: %v", err)
	}
	if len(got) != len(values) {
		t.Fatalf("ReadArray returned %d values, want %d",
			len(got), len(values))
	}
	for i, v := range got {
		if v != values[i] {
			t.Fatalf("element %d: got %v want %v", i, v, values[i])
		}
	}
}
