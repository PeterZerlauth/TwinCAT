//go:build linux

package router

import "os"

// hostOSDescription reads the distro name from
// /etc/os-release, falling back to "Linux".
func hostOSDescription() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "Linux"
	}
	if name := parseOSRelease(b); name != "" {
		return name
	}
	return "Linux"
}
