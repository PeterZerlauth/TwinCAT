//go:build !linux && !darwin && !windows

package router

import "runtime"

// hostOSDescription names the platform for the rare
// ports (freebsd, solaris, ...); no version source.
func hostOSDescription() string {
	return runtime.GOOS
}
