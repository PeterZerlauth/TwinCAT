package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/kardianos/service"
)

// serviceName is the OS service-manager name; it must
// not contain spaces.
const serviceName = "AdsRouter"

// serviceDescription names the product in services lists.
const serviceDescription = "AMS router for the TwinCAT ADS protocol"

// defaultConfigJSON is written when a config file is
// missing: service start and the XDG user config path.
const defaultConfigJSON = `{
  "AmsRouter": {
    "Name": "LocalSystem",
    "TcpPort": 48898,
    "UdpPort": 48899,
    "RemoteConnections": [
      {
        "Name": "plc",
        "Address": "192.168.56.1",
        "NetId": "192.168.56.1.1.1",
        "Type": "TCP_IP"
      }
    ]
  }
}
`

// serviceProgram adapts the router to the service
// interface; the service manager starts and stops it.
type serviceProgram struct {
	configPath string // config file the service runs with
	level      int    // slog level overriding Logging.Level
	levelSet   bool   // -log was passed on the command line
	r          *router.Router
}

// resolveServiceConfigPath picks the service config
// file: the -config value when given, else config.json
// next to the executable.
func resolveServiceConfigPath(config *explicitString) string {
	if config.visited {
		abs, err := filepath.Abs(config.val)
		if err != nil {
			return config.val
		}
		return abs
	}
	exe, err := os.Executable()
	if err != nil {
		return configFileName
	}
	return filepath.Join(filepath.Dir(exe), configFileName)
}

// ensureConfig returns the config path, writing a
// default config file there when none exists yet.
func (p *serviceProgram) ensureConfig() (string, error) {
	if _, err := os.Stat(p.configPath); err == nil {
		return p.configPath, nil
	}
	if err := os.MkdirAll(filepath.Dir(p.configPath), 0o755); err != nil {
		return "", fmt.Errorf("service: create config dir: %w", err)
	}
	if err := os.WriteFile(p.configPath, []byte(defaultConfigJSON), 0o644); err != nil {
		return "", fmt.Errorf("service: write default config: %w", err)
	}
	return p.configPath, nil
}

// Start launches the router; the service manager
// reports the outcome from the returned error.
func (p *serviceProgram) Start(s service.Service) error {
	cfg, err := p.ensureConfig()
	if err != nil {
		return err
	}
	r, err := router.NewRouter(cfg)
	if err != nil {
		return err
	}
	if p.levelSet {
		r.Logging(slog.Level(p.level))
	}
	enableUDPDefault(r)
	if err := r.Start(); err != nil {
		return err
	}
	p.r = r
	info := r.ConfigInfo()
	p.logServicef(s, "config: %s; router %s (%s); routes: %d",
		configSourceLabel(info.Source), info.Name, r.NetId().String(), len(info.Routes))
	p.logServicef(s, "ADS Router listening on %s", r.ListenAddress())
	if r.UDPListenAddress() != "" {
		p.logServicef(s, "ADS UDP discovery/addroute on %s", r.UDPListenAddress())
	}
	return nil
}

// Stop shuts the router down and waits for it to exit.
func (p *serviceProgram) Stop(_ service.Service) error {
	if p.r == nil {
		return nil
	}
	r := p.r
	p.r = nil
	if err := r.Stop(); err != nil {
		return err
	}
	r.Wait()
	return nil
}

// logServicef writes a message to the service-manager
// log (Windows Event Log); failures are non-fatal.
func (p *serviceProgram) logServicef(s service.Service, format string, args ...any) {
	logger, err := s.Logger(nil)
	if err != nil {
		return
	}
	_ = logger.Infof(format, args...)
}

// serviceConfig builds the service definition: automatic
// start on boot and restart on crash.
func serviceConfig(configPath string) service.Config {
	return service.Config{
		Name:        serviceName,
		DisplayName: "ADS Router (TwinCAT ADS)",
		Description: serviceDescription,
		Arguments:   []string{"-service", "-config", configPath},
		Option: service.KeyValue{
			"StartType":              "automatic",
			"OnFailure":              "restart",
			"OnFailureDelayDuration": "5s",
			"OnFailureResetPeriod":   60,
		},
	}
}

// serviceOps bundles the service-mode flag values.
type serviceOps struct {
	run, install, uninstall, start, stop, status bool
}

// handleServiceOp runs the requested service operation;
// it reports whether one was requested.
func handleServiceOp(config *explicitString, level int, levelSet bool, ops serviceOps) (bool, error) {
	switch {
	case ops.run:
		return true, serviceRun(config, level, levelSet)
	case ops.install:
		// Console parity: an explicitly named config
		// file must exist at install time. The service
		// runs with the config's own Logging settings.
		if config.visited {
			if _, err := os.Stat(config.val); err != nil {
				return true, err
			}
		}
		return true, serviceInstall(config)
	case ops.uninstall:
		return true, serviceUninstall()
	case ops.start:
		return true, serviceStart()
	case ops.stop:
		return true, serviceStop()
	case ops.status:
		return true, serviceStatus()
	}
	return false, nil
}
