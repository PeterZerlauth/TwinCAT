//go:build realtc

package realtc

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestCreateVariableHandleRelease: 0xF003 resolve + 0xF006 release.
func TestCreateVariableHandleRelease(t *testing.T) {
	c := connect(t)
	h := symHandle(t, c)
	if err := c.DeleteVariableHandle(h); err != nil {
		t.Fatalf("DeleteVariableHandle: %v", err)
	}
}

// TestSymbolInfo: 0xF009 info by name.
func TestSymbolInfo(t *testing.T) {
	c := connect(t)
	e := symInfo(t, c)
	if e.Name == "" {
		t.Fatal("empty symbol name")
	}
	t.Logf("%s: type=%s size=%d dt=%s", e.Name, e.Type, e.Size,
		ads.DataTypeName(e.DataType))
}

// TestSymbolInfoRaw: raw 0xF009 blob.
func TestSymbolInfoRaw(t *testing.T) {
	c := connect(t)
	blob, err := c.SymbolInfoRaw(testSymbol())
	if err != nil {
		t.Fatalf("SymbolInfoRaw: %v", err)
	}
	if len(blob) < 30 {
		t.Fatalf("short symbol info blob: %d bytes", len(blob))
	}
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
