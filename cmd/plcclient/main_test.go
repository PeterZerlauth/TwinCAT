package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// captureStdout redirects os.Stdout for the duration
// of fn and returns what was written to it. reportf
// prints to both stdout and the report file; tests
// silence the stdout half to keep go test output clean.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatalf("temp file: %v", err)
	}
	os.Stdout = f
	fn()
	os.Stdout = old
	f.Close()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	return string(data)
}

// tempReport creates a report file in a temp dir and
// returns it along with a closer that also returns the
// file contents.
func tempReport(t *testing.T) (*os.File, func() string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "result.md")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create report: %v", err)
	}
	return f, func() string {
		f.Close()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read report: %v", err)
		}
		return string(data)
	}
}

func TestReportfWritesToStdoutAndFile(t *testing.T) {
	report, contents := tempReport(t)
	stdout := captureStdout(t, func() {
		reportf(report, "hello %s %d\n", "world", 42)
	})
	file := contents()
	if !strings.Contains(file, "hello world 42\n") {
		t.Errorf("report file missing formatted line, got %q", file)
	}
	if !strings.Contains(stdout, "hello world 42\n") {
		t.Errorf("stdout missing formatted line, got %q", stdout)
	}
}

func TestTestResultPass(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() {
		ok := testResult(report, "MyOp", nil)
		if !ok {
			t.Error("testResult with nil error must return true")
		}
	})
	file := contents()
	if !strings.Contains(file, "[PASS] MyOp\n") {
		t.Errorf("report missing PASS line, got %q", file)
	}
	if strings.Contains(file, "[FAIL]") {
		t.Errorf("report must not contain FAIL line, got %q", file)
	}
}

func TestTestResultFail(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() {
		ok := testResult(report, "MyOp", errors.New("boom"))
		if ok {
			t.Error("testResult with error must return false")
		}
	})
	file := contents()
	if !strings.Contains(file, "[FAIL] MyOp: boom\n") {
		t.Errorf("report missing FAIL line with error, got %q", file)
	}
}

func TestFinishReportsPass(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() { finish(report, false) })
	file := contents()
	if !strings.Contains(file, "Overall status: PASS") {
		t.Errorf("finish(false) must report PASS, got %q", file)
	}
	if !strings.Contains(file, "## Overall Result") {
		t.Errorf("finish must write Overall Result header, got %q", file)
	}
	if !strings.Contains(file, "Test completed at:") {
		t.Errorf("finish must write completion timestamp, got %q", file)
	}
}

func TestFinishReportsFail(t *testing.T) {
	report, contents := tempReport(t)
	captureStdout(t, func() { finish(report, true) })
	file := contents()
	if !strings.Contains(file, "Overall status: FAIL") {
		t.Errorf("finish(true) must report FAIL, got %q", file)
	}
}

// TestPrintDataTypeProbe: the recursive dump must carry
// wire offsets, flags, array dims, attributes and enum
// values at every nesting level.
func TestPrintDataTypeProbe(t *testing.T) {
	stProbe := ads.DataTypeEntry{
		Name: "ST_Probe", TypeName: "ST_Probe",
		Size: 12, Offset: 0, BaseTypeId: 0x1A,
		ArrayDim: []ads.DataTypeArrayDim{{LowerBound: 0, Elements: 2}},
		SubEntries: []ads.DataTypeEntry{
			{Name: "Counter", TypeName: "DINT", Size: 4, Offset: 0, BaseTypeId: ads.DINT},
			{Name: "Flag", TypeName: "BOOL", Size: 1, Offset: 4,
				BaseTypeId: ads.BOOL, Flags: ads.DTFlagBitType},
			{Name: "Scale", TypeName: "REAL", Size: 4, Offset: 8, BaseTypeId: ads.REAL},
		},
	}
	eProbe := ads.DataTypeEntry{
		Name: "E_Probe", TypeName: "E_Probe",
		Size: 4, Offset: 0, BaseTypeId: ads.DINT,
		Flags: ads.DTFlagEnum | ads.DTFlagAttributes,
		Attributes: []ads.DataTypeAttribute{
			{Name: "TcContextName", Value: "PlcTask"},
		},
		EnumValues: []ads.DataTypeEnumValue{
			{Name: "Off", Value: []byte{0, 0, 0, 0}},
			{Name: "On", Value: []byte{1, 0, 0, 0}},
		},
	}

	report, contents := tempReport(t)
	captureStdout(t, func() {
		printDataType(report, stProbe, 0)
		printDataType(report, eProbe, 0)
	})
	file := contents()

	wants := []string{
		// Root lines carry size, offset, base and flags.
		"- `ST_Probe` (ST_Probe, 12 bytes, offset 0, base 0x1A, flags 0x0)",
		"- `E_Probe` (E_Probe, 4 bytes, offset 0, base 0x3, flags 0x3000)",
		// Array dimension line.
		"  - array [0..1], 2 elements",
		// Fields recurse one level deeper, offsets intact.
		"  - `Counter` (DINT, 4 bytes, offset 0, base 0x3, flags 0x0)",
		"  - `Flag` (BOOL, 1 bytes, offset 4, base 0x21, flags 0x20)",
		"  - `Scale` (REAL, 4 bytes, offset 8, base 0x4, flags 0x0)",
		// Attributes and enum values.
		"  - attribute `TcContextName: PlcTask`",
		"  - enum value `Off` = [0 0 0 0]",
		"  - enum value `On` = [1 0 0 0]",
	}
	for _, w := range wants {
		if !strings.Contains(file, w) {
			t.Errorf("dump missing %q, got:\n%s", w, file)
		}
	}
}

// TestPrintDataTypeNesting: a two-level tree indents the
// deepest fields by four spaces.
func TestPrintDataTypeNesting(t *testing.T) {
	deep := ads.DataTypeEntry{
		Name: "inner", TypeName: "DINT", Size: 4, Offset: 4, BaseTypeId: ads.DINT,
	}
	mid := ads.DataTypeEntry{
		Name: "mid", TypeName: "ST_Mid", Size: 8, Offset: 0, BaseTypeId: 0x1A,
		SubEntries: []ads.DataTypeEntry{deep},
	}
	root := ads.DataTypeEntry{
		Name: "root", TypeName: "ST_Root", Size: 8, Offset: 0, BaseTypeId: 0x1A,
		SubEntries: []ads.DataTypeEntry{mid},
	}
	report, contents := tempReport(t)
	captureStdout(t, func() { printDataType(report, root, 0) })
	file := contents()
	if !strings.Contains(file, "  - `mid` (ST_Mid, 8 bytes, offset 0") {
		t.Errorf("first-level field must indent two spaces, got:\n%s", file)
	}
	if !strings.Contains(file, "    - `inner` (DINT, 4 bytes, offset 4") {
		t.Errorf("nested field must indent four spaces, got:\n%s", file)
	}
}

// TestAutoValue: the member lookup finds decoded members
// by name and reports absent members as nil.
func TestAutoValue(t *testing.T) {
	members := []client.StructMember{
		{Name: "Counter", Value: int32(7)},
		{Name: "Flag", Value: true},
	}
	if got := autoValue(members, "Counter"); got != int32(7) {
		t.Errorf("autoValue(Counter) = %v, want 7", got)
	}
	if got := autoValue(members, "Flag"); got != true {
		t.Errorf("autoValue(Flag) = %v, want true", got)
	}
	if got := autoValue(members, "Missing"); got != nil {
		t.Errorf("autoValue(Missing) = %v, want nil", got)
	}
}
