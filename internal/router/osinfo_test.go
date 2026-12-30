package router

import (
	"runtime"
	"strings"
	"testing"
)

func TestParseOSRelease(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{"double-quoted", "NAME=x\nPRETTY_NAME=\"Arch Linux\"\n", "Arch Linux"},
		{"unquoted", "PRETTY_NAME=NixOS 25.05\n", "NixOS 25.05"},
		{"single-quoted", "PRETTY_NAME='Ubuntu 24.04'\n", "Ubuntu 24.04"},
		{"absent", "NAME=x\nVERSION=1\n", ""},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		if got := parseOSRelease([]byte(tt.data)); got != tt.want {
			t.Errorf("%s: parseOSRelease = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestParsePlistProductVersion(t *testing.T) {
	const plist = `<?xml version="1.0"?>
<plist version="1.0">
<dict>
	<key>ProductName</key>
	<string>Mac OS X</string>
	<key>ProductVersion</key>
	<string>15.2</string>
	<key>BuildVersion</key>
	<string>24C101</string>
</dict>
</plist>`
	if got := parsePlistProductVersion([]byte(plist)); got != "15.2" {
		t.Errorf("parsePlistProductVersion = %q, want 15.2", got)
	}
	if got := parsePlistProductVersion([]byte("<dict></dict>")); got != "" {
		t.Errorf("missing key = %q, want empty", got)
	}
}

// TestDiscoveryOsData checks the OS_DATA block shape:
// product banner, detected OS, GOOS/GOARCH suffix.
func TestDiscoveryOsData(t *testing.T) {
	d := discoveryOsData()
	if !strings.HasPrefix(d, "Go AMS router "+routerVersion+" ") {
		t.Errorf("discoveryOsData = %q, want product prefix", d)
	}
	if !strings.Contains(d, runtime.GOOS+"/"+runtime.GOARCH) {
		t.Errorf("discoveryOsData = %q, want platform suffix", d)
	}
}
