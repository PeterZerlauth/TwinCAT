//go:build windows

package router

import (
	"fmt"
	"syscall"
	"unsafe"
)

// osVersionInfoExW mirrors Win32 OSVERSIONINFOEXW;
// RtlGetVersion requires the full struct layout.
type osVersionInfoExW struct {
	size, major, minor, build, platform uint32
	cszyVersion                         [128]uint16
	spMajor, spMinor, suite             uint16
	productType, reserved               uint8
}

// hostOSDescription asks ntdll RtlGetVersion for the
// real version; GetVersion is faked on Win8.1+.
func hostOSDescription() string {
	var vi osVersionInfoExW
	vi.size = uint32(unsafe.Sizeof(vi))
	rtl := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion")
	if _, _, err := rtl.Call(uintptr(unsafe.Pointer(&vi))); err != nil || vi.major == 0 {
		return "Windows"
	}
	return fmt.Sprintf("Windows %d.%d (build %d)", vi.major, vi.minor, vi.build)
}
