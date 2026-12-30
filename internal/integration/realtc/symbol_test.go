//go:build realtc

package realtc

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestCreateHandleRelease: 0xF003 resolve + 0xF006 release.
func TestCreateHandleRelease(t *testing.T) {
	c := connect(t)
	h := symHandle(t, c)
	if err := c.DeleteHandle(h); err != nil {
		t.Fatalf("DeleteHandle: %v", err)
	}
}

// TestReadSymbol: 0xF009 info by name.
func TestReadSymbol(t *testing.T) {
	c := connect(t)
	e := symInfo(t, c)
	if e.Name == "" {
		t.Fatal("empty symbol name")
	}
	t.Logf("%s: type=%s size=%d dt=%s", e.Name, e.Type, e.Size,
		ads.DataTypeName(e.DataType))
}

// TestListSymbols: symbol table upload (0xF00B/0xF00C).
func TestListSymbols(t *testing.T) {
	c := connect(t)
	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no symbols in the PLC project")
	}
	var found bool
	for _, e := range entries {
		if e.Name == testSymbol() {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("%s missing from the symbol table", testSymbol())
	}
	t.Logf("%d symbols uploaded", len(entries))
}

// TestDataTypes: 0xF008 data types.
func TestDataTypes(t *testing.T) {
	c := connect(t)
	dts, err := c.DataTypes()
	if err != nil {
		t.Fatalf("DataTypes: %v", err)
	}
	t.Logf("%d data types", len(dts))
}

// TestDownloadSymbols: 0xF00A; opt-in.
func TestDownloadSymbols(t *testing.T) {
	if !envSet("REALTC_ALLOW_DOWNLOAD") {
		t.Skip("set REALTC_ALLOW_DOWNLOAD=1 to run")
	}
	c := connect(t)
	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) == 0 {
		t.Skip("empty symbol table; nothing to download")
	}
	if err := c.DownloadSymbols(entries); err != nil {
		t.Fatalf("DownloadSymbols: %v", err)
	}
}

// TestSymbolAttributes: the 0xF00C attribute section.
// The plc/ XML declares OPC.UA.DA on MAIN.byWord; the PLC
// itself adds TcContextName / const_runtime_replaced.
func TestSymbolAttributes(t *testing.T) {
	c := connect(t)
	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	var total int
	for _, e := range entries {
		for _, a := range e.Attributes {
			total++
			t.Logf("%s: %s = %q", e.Name, a.Name, a.Value)
		}
	}
	if total == 0 {
		t.Fatal("no attributes in the upload; re-import " +
			"cmd/plcclient/plc and rebuild the PLC project")
	}
}

// TestListDataTypes: the 0xF00E named-type upload must
// carry the plc/ project's own types.
func TestListDataTypes(t *testing.T) {
	c := connect(t)
	types, err := c.ListDataTypes()
	if err != nil {
		t.Fatalf("ListDataTypes: %v", err)
	}
	if len(types) == 0 {
		t.Fatal("no data types uploaded")
	}
	want := map[string]bool{"ST_RealtcTest": false, "FB_RealtcRpc": false}
	for _, dt := range types {
		t.Logf("%s (%s, %d bytes)", dt.Name, dt.TypeName, dt.Size)
		if _, ok := want[dt.Name]; ok {
			want[dt.Name] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("data type %s missing from the upload; "+
				"re-import cmd/plcclient/plc and rebuild", name)
		}
	}
}
