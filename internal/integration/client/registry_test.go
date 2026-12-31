// End-to-end registry tests: Go client → Go router →
// Go server registry service, mirroring the C++
// RegistryAccess import/export cycle.
package integration

import (
	"os"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// TestRegistryImportExportEndToEnd imports a .REG file,
// walks it back with Enumerate/Export, then deletes the
// subtree through a delete-hive import.
func TestRegistryImportExportEndToEnd(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	in := "Windows Registry Editor Version 5.00\n" +
		"\n" +
		"[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E]\n" +
		"\"Alpha\"=\"one\"\n" +
		"\"Zeta\"=dword:0000002a\n" +
		"\n" +
		"[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubB]\n" +
		"@=\"beta\"\n" +
		"\n" +
		"[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubA]\n" +
		"\"Bin\"=hex:01,02,03\n"
	if err := c.ImportRegistry([]byte(in)); err != nil {
		t.Fatalf("ImportRegistry: %v", err)
	}

	// The values come back name-sorted with their types.
	root := client.RegistryEntry{
		Hive:   ads.IGrpRegHKeyLocalMachine,
		Buffer: []byte("SOFTWARE\\E2E\x00"),
		KeyLen: len("SOFTWARE\\E2E") + 1,
	}
	values, err := c.EnumerateRegistry(root, ads.RegFlagEnumValueVTD, 0x800)
	if err != nil {
		t.Fatalf("enumerate values: %v", err)
	}
	if len(values) != 2 {
		t.Fatalf("value count = %d, want 2", len(values))
	}
	if values[0].Type != client.RegSZ || values[1].Type != client.RegDWORD {
		t.Errorf("value types = %d, %d; want REG_SZ, REG_DWORD",
			values[0].Type, values[1].Type)
	}

	// The DWORD quirk: 0000002a in, 2a000000 out.
	export, err := c.ExportRegistry(`HKEY_LOCAL_MACHINE\SOFTWARE\E2E`)
	if err != nil {
		t.Fatalf("ExportRegistry: %v", err)
	}
	// Values name-sorted; children reversed at the queue
	// front like the C++ Export (SubB before SubA).
	want := "Windows Registry Editor Version 5.00\n" +
		"\n[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E]\n" +
		"\"Alpha\"=\"one\"\n" +
		"\"Zeta\"=dword:2a000000\n" +
		"\n[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubB]\n" +
		"@=\"beta\"\n" +
		"\n[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubA]\n" +
		"\"Bin\"=hex:01,02,03\n" +
		"\n"
	if string(export) != want {
		t.Errorf("export =\n%q\nwant\n%q", export, want)
	}

	// Delete the subtree; a missing key must be tolerated.
	del := "Windows Registry Editor Version 5.00\n" +
		"\n[-HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubA]\n" +
		"\n[-HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E\\SubB]\n" +
		"\n[-HKEY_LOCAL_MACHINE\\SOFTWARE\\NoSuchKey]\n"
	if err := c.ImportRegistry([]byte(del)); err != nil {
		t.Fatalf("delete import: %v", err)
	}

	export, err = c.ExportRegistry(`HKEY_LOCAL_MACHINE\SOFTWARE\E2E`)
	if err != nil {
		t.Fatalf("ExportRegistry after delete: %v", err)
	}
	wantAfter := "Windows Registry Editor Version 5.00\n" +
		"\n[HKEY_LOCAL_MACHINE\\SOFTWARE\\E2E]\n" +
		"\"Alpha\"=\"one\"\n" +
		"\"Zeta\"=dword:2a000000\n" +
		"\n"
	if string(export) != wantAfter {
		t.Errorf("export after delete =\n%q\nwant\n%q", export, wantAfter)
	}
}

// TestRegistryImportVerifyRoundTrip feeds the vendored
// simple.reg through Import and VerifyRegFile.
func TestRegistryImportVerifyRoundTrip(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	// The file must parse and re-render before we touch
	// the device (Verify is device-free).
	data, err := os.ReadFile("../../third_party/ADS/tools/test-data/simple.reg")
	if err != nil {
		t.Skipf("simple.reg not available: %v", err)
	}
	rendered, err := client.VerifyRegFile(data)
	if err != nil {
		t.Fatalf("VerifyRegFile: %v", err)
	}
	if err := c.ImportRegistry(data); err != nil {
		t.Fatalf("ImportRegistry: %v", err)
	}

	// The imported subtree exports with the same values;
	// only the key order and DWORD rendering may differ.
	export, err := c.ExportRegistry(`HKEY_LOCAL_MACHINE\SOFTWARE\Test`)
	if err != nil {
		t.Fatalf("ExportRegistry: %v", err)
	}
	for _, want := range []string{
		"\"REG_SZ\"=\"str\"",
		"\"REG_DWORD\"=dword:72727272",
		"\"REG_QWORD\"=hex(b):78,56,34,12,78,56,34,12",
		"@=\"Default\"",
		"\"SubSubValue\"=\"SomeData\"",
	} {
		if !strings.Contains(string(export), want) {
			t.Errorf("export missing %q", want)
		}
	}
	if !strings.Contains(string(rendered), "Windows Registry Editor Version 5.00") {
		t.Error("Verify output lost the header")
	}
}
