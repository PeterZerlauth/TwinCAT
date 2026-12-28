// Package logging is the shared protocol logger for client,
// server, and router. Off by default; see Logger.
package logging

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
)

// Logger is a toggleable protocol logger; the zero
// value is off. Use New. Concurrency-safe.
type Logger struct {
	enabled atomic.Bool
}

// New returns a Logger with logging disabled.
func New() *Logger { return &Logger{} }

// Enable turns logging on or off at any time.
func (l *Logger) Enable(on bool) { l.enabled.Store(on) }

// Enabled reports whether logging is on. Guard Logf
// call sites with it to stay allocation-free while off.
func (l *Logger) Enabled() bool { return l.enabled.Load() }

// Logf prints "[fn] message" to stderr; fn is the short
// name of the calling function. Guard with Enabled.
func (l *Logger) Logf(format string, args ...any) {
	if !l.enabled.Load() {
		return
	}
	pc, _, _, ok := runtime.Caller(1)
	fn := "?"
	if ok {
		fn = shortName(pc)
	}
	fmt.Fprintf(os.Stderr, "[%s] %s\n", fn, fmt.Sprintf(format, args...))
}

// shortName reduces a runtime name to its short form:
// ".../client.(*Client).Connect" -> "Connect".
func shortName(pc uintptr) string {
	name := runtime.FuncForPC(pc).Name()
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndex(name, ")."); i >= 0 {
		return name[i+2:]
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	return name
}
