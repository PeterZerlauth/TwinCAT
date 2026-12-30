//go:build windows

package main

import (
	"fmt"

	"github.com/kardianos/service"
)

// serviceRun runs the router under the Windows service
// manager; it blocks until the service stops.
func serviceRun(config *explicitString, level int, levelSet bool) error {
	s, err := newService(resolveServiceConfigPath(config), level, levelSet)
	if err != nil {
		return err
	}
	return s.Run()
}

// serviceInstall registers the router as a Windows
// service: automatic start on boot, restart on crash.
// The service runs with the config's own Logging.
func serviceInstall(config *explicitString) error {
	s, err := newService(resolveServiceConfigPath(config), 0, false)
	if err != nil {
		return err
	}
	if err := s.Install(); err != nil {
		return err
	}
	fmt.Printf("Installed service %q\n", serviceName)
	fmt.Println("Start it with: ads-router.exe -start")
	return nil
}

// serviceUninstall removes the installed Windows service.
func serviceUninstall() error {
	s, err := newService("", 0, false)
	if err != nil {
		return err
	}
	if err := s.Uninstall(); err != nil {
		return err
	}
	fmt.Printf("Removed service %q\n", serviceName)
	return nil
}

// serviceStart starts the installed Windows service.
func serviceStart() error {
	s, err := newService("", 0, false)
	if err != nil {
		return err
	}
	if err := s.Start(); err != nil {
		return err
	}
	fmt.Printf("Started service %q\n", serviceName)
	return nil
}

// serviceStop stops the installed Windows service.
func serviceStop() error {
	s, err := newService("", 0, false)
	if err != nil {
		return err
	}
	if err := s.Stop(); err != nil {
		return err
	}
	fmt.Printf("Stopped service %q\n", serviceName)
	return nil
}

// serviceStatus prints the state of the installed service.
func serviceStatus() error {
	s, err := newService("", 0, false)
	if err != nil {
		return err
	}
	st, err := s.Status()
	if err != nil {
		return err
	}
	switch st {
	case service.StatusRunning:
		fmt.Printf("Service %q: running\n", serviceName)
	case service.StatusStopped:
		fmt.Printf("Service %q: stopped\n", serviceName)
	default:
		fmt.Printf("Service %q: unknown (installed?)\n", serviceName)
	}
	return nil
}

// newService pairs the router program with its service
// definition.
func newService(configPath string, level int, levelSet bool) (service.Service, error) {
	p := &serviceProgram{configPath: configPath, level: level, levelSet: levelSet}
	cfg := serviceConfig(configPath)
	return service.New(p, &cfg)
}
