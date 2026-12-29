package router

import (
	"bytes"
	"runtime"
	"strings"
	"sync"
)

// hostOS caches the detected OS description; the
// OS_DATA block is read once, not per discovery.
var hostOS = sync.OnceValue(hostOSDescription)

// discoveryOsData is the free-form OS_DATA block:
// product banner, detected OS, platform.
func discoveryOsData() string {
	return "Go AMS router " + routerVersion + " " +
		hostOS() + " " + runtime.GOOS + "/" + runtime.GOARCH
}

// parseOSRelease extracts the PRETTY_NAME value from
// an /etc/os-release body; "" when absent.
func parseOSRelease(data []byte) string {
	const key = "PRETTY_NAME="
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte(key)) {
			continue
		}
		v := strings.Trim(string(line[len(key):]), "\"'")
		return strings.TrimSpace(v)
	}
	return ""
}

// parsePlistProductVersion extracts the ProductVersion
// string value from a SystemVersion.plist body.
func parsePlistProductVersion(data []byte) string {
	const key = "ProductVersion"
	i := bytes.Index(data, []byte(key))
	if i < 0 {
		return ""
	}
	rest := data[i+len(key):]
	s := bytes.Index(rest, []byte("<string>"))
	if s < 0 {
		return ""
	}
	rest = rest[s+len("<string>"):]
	e := bytes.Index(rest, []byte("</string>"))
	if e < 0 {
		return ""
	}
	return strings.TrimSpace(string(rest[:e]))
}
