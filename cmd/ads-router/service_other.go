//go:build !windows

package main

import "errors"

// errNoService explains the platform split: only the
// Windows SCM is wired into the service flags here.
var errNoService = errors.New(
	"OS service management is Windows-only; on Linux and macOS use the " +
		"packaged systemd user unit or launchd agent (see packaging/README.md), " +
		"or 'make -C internal start' as an interim")

// serviceRun is unsupported off Windows.
func serviceRun(_ *explicitString, _ int, _ bool) error { return errNoService }

// serviceInstall is unsupported off Windows.
func serviceInstall(_ *explicitString) error { return errNoService }

// serviceUninstall is unsupported off Windows.
func serviceUninstall() error { return errNoService }

// serviceStart is unsupported off Windows.
func serviceStart() error { return errNoService }

// serviceStop is unsupported off Windows.
func serviceStop() error { return errNoService }

// serviceStatus is unsupported off Windows.
func serviceStatus() error { return errNoService }
