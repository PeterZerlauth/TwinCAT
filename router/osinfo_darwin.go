//go:build darwin

package router

import "os"

// systemVersionPlist carries the macOS product
// version on every supported macOS release.
const systemVersionPlist = "/System/Library/CoreServices/SystemVersion.plist"

// hostOSDescription reads the macOS version from the
// system plist, falling back to "macOS".
func hostOSDescription() string {
	b, err := os.ReadFile(systemVersionPlist)
	if err != nil {
		return "macOS"
	}
	if v := parsePlistProductVersion(b); v != "" {
		return "macOS " + v
	}
	return "macOS"
}
