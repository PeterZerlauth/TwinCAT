package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/logging"
)

// DefaultTcpPort is the default AMS/TCP router port.
const DefaultTcpPort = ads.DefaultRouterPort

// DefaultTlsPort is the default Secure ADS TLS port.
const DefaultTlsPort = 8016

// DefaultUdpPort is the default UDP services port
// (broadcast discovery + ADDROUTE routes).
const DefaultUdpPort = 48899

// TlsUserConfig is one inbound credential pair.
type TlsUserConfig struct {
	Username string `json:"Username"`
	Password string `json:"Password"`
}

// TlsConnConfig is the on-disk TLS config; ToRuntime
// converts it to the runtime TlsConfig.
type TlsConnConfig struct {
	Mode         string          `json:"Mode"`         // "SelfSigned" or "SharedCA"
	Fingerprint  string          `json:"Fingerprint"`  // SelfSigned: expected SHA-256 (hex)
	CertFile     string          `json:"CertFile"`     // PEM client/server cert
	KeyFile      string          `json:"KeyFile"`      // PEM private key
	PfxFile      string          `json:"PfxFile"`      // PKCS#12 identity (.pfx/.p12)
	PfxPassword  string          `json:"PfxPassword"`  // PKCS#12 password
	CaFile       string          `json:"CaFile"`       // PEM CA cert (SharedCA)
	IgnoreCn     bool            `json:"IgnoreCn"`     // skip hostname verification
	Username     string          `json:"Username"`     // optional credential
	Password     string          `json:"Password"`     // optional credential
	Hostname     string          `json:"Hostname"`     // override sent hostname
	AllowedUsers []TlsUserConfig `json:"AllowedUsers"` // inbound-accepted credentials
}

// ToRuntime converts the config to a runtime TlsConfig,
// or nil when Mode is empty.
func (t *TlsConnConfig) ToRuntime() *TlsConfig {
	if t == nil || t.Mode == "" {
		return nil
	}
	rt := &TlsConfig{
		Mode:        t.Mode,
		Fingerprint: t.Fingerprint,
		CertFile:    t.CertFile,
		KeyFile:     t.KeyFile,
		PfxFile:     t.PfxFile,
		PfxPassword: t.PfxPassword,
		CaFile:      t.CaFile,
		IgnoreCn:    t.IgnoreCn,
		Username:    t.Username,
		Password:    t.Password,
		Hostname:    t.Hostname,
	}
	if len(t.AllowedUsers) > 0 {
		rt.AllowedUsers = make([]TlsUser, len(t.AllowedUsers))
		for i, u := range t.AllowedUsers {
			rt.AllowedUsers[i] = TlsUser(u)
		}
	}
	return rt
}

// RemoteConn is one entry of the router's route table.
type RemoteConn struct {
	Name           string         `json:"Name"`                     // label
	Address        string         `json:"Address"`                  // hostname (DNS) or IPv4 dotted-decimal
	NetId          string         `json:"NetId"`                    // remote AMS NetId
	Type           string         `json:"Type"`                     // "TCP_IP" (the only supported type)
	Tls            *TlsConnConfig `json:"Tls,omitempty"`            // Secure ADS: TLS for this route
	Unidirectional bool           `json:"Unidirectional,omitempty"` // send-only: refuse inbound requests
}

// LoggingConfig is the router's log config: a level name
// and an optional log file (empty = stderr).
type LoggingConfig struct {
	Level string `json:"Level"` // .NET-style name, case-insensitive
	File  string `json:"File"`  // log file path; "" logs to stderr
}

// RouterConfig is the on-disk router JSON config shape.
type RouterConfig struct {
	AmsRouter struct {
		Name                   string         `json:"Name"`
		NetId                  string         `json:"NetId"`
		TcpPort                int            `json:"TcpPort"`
		TlsPort                int            `json:"TlsPort"`                          // Secure ADS inbound listener (default 8016)
		UdpPort                int            `json:"UdpPort"`                          // UDP discovery/ADDROUTE listener (0 = off)
		AllowUnsecureAds       *bool          `json:"AllowUnsecureAds,omitempty"`       // nil = true (plain ADS allowed)
		DisableAdsTcpListening bool           `json:"DisableAdsTcpListening,omitempty"` // no plain AMS/TCP listener
		DisableAdsTlsListening bool           `json:"DisableAdsTlsListening,omitempty"` // no Secure ADS TLS listener
		DisableAdsDiscovery    bool           `json:"DisableAdsDiscovery,omitempty"`    // no UDP discovery/ADDROUTE
		Logging                LoggingConfig  `json:"Logging"`                          // log level + optional file
		Tls                    *TlsConnConfig `json:"Tls,omitempty"`                    // inbound listener TLS identity
		RemoteConnections      []RemoteConn   `json:"RemoteConnections"`
	} `json:"AmsRouter"`
}

// allowUnsecure reports whether plain (unencrypted) ADS
// is accepted. Unset defaults to true (Beckhoff parity).
func (c *RouterConfig) allowUnsecure() bool {
	return c.AmsRouter.AllowUnsecureAds == nil || *c.AmsRouter.AllowUnsecureAds
}

// LoadConfig reads and validates a router config file.
func LoadConfig(path string) (*RouterConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data)
}

// ParseConfig unmarshals and validates config JSON.
// AmsRouter__* environment variables override the JSON.
func ParseConfig(data []byte) (*RouterConfig, error) {
	var cfg RouterConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("router: bad config: %w", err)
	}
	if err := cfg.applyEnvOverrides(); err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// applyEnvOverrides layers AmsRouter__* environment
// variables over the parsed config; env wins over JSON.
// RemoteConnections and Tls.* stay file-only.
func (c *RouterConfig) applyEnvOverrides() error {
	a := &c.AmsRouter
	overlayStr("AmsRouter__Name", &a.Name)
	overlayStr("AmsRouter__NetId", &a.NetId)
	overlayStr("AmsRouter__Logging__Level", &a.Logging.Level)
	overlayStr("AmsRouter__Logging__File", &a.Logging.File)
	if v, ok := os.LookupEnv("AmsRouter__AllowUnsecureAds"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("router: AmsRouter__AllowUnsecureAds: %w", err)
		}
		a.AllowUnsecureAds = &b
	}
	for _, p := range []struct {
		env string
		dst *bool
	}{
		{"AmsRouter__DisableAdsTcpListening", &a.DisableAdsTcpListening},
		{"AmsRouter__DisableAdsTlsListening", &a.DisableAdsTlsListening},
		{"AmsRouter__DisableAdsDiscovery", &a.DisableAdsDiscovery},
	} {
		if v, ok := os.LookupEnv(p.env); ok {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return fmt.Errorf("router: %s: %w", p.env, err)
			}
			*p.dst = b
		}
	}
	for _, p := range []struct {
		env string
		dst *int
	}{
		{"AmsRouter__TcpPort", &a.TcpPort},
		{"AmsRouter__TlsPort", &a.TlsPort},
		{"AmsRouter__UdpPort", &a.UdpPort},
	} {
		if v, ok := os.LookupEnv(p.env); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("router: %s: %w", p.env, err)
			}
			*p.dst = n
		}
	}
	return nil
}

// overlayStr copies env into dst when env is set.
func overlayStr(env string, dst *string) {
	if v, ok := os.LookupEnv(env); ok {
		*dst = v
	}
}

// validate checks the config invariants.
func (c *RouterConfig) validate() error {
	// Empty NetId is valid: bind() derives one from
	// the host at Start (zero-config).
	if c.AmsRouter.NetId != "" {
		if _, err := ads.ParseNetId(c.AmsRouter.NetId); err != nil {
			return fmt.Errorf("router: AmsRouter.NetId: %w", err)
		}
	}
	if c.AmsRouter.TcpPort == 0 {
		c.AmsRouter.TcpPort = DefaultTcpPort
	}
	if c.AmsRouter.TcpPort < 0 || c.AmsRouter.TcpPort > 65535 {
		return fmt.Errorf("router: AmsRouter.TcpPort out of range: %d", c.AmsRouter.TcpPort)
	}
	if c.AmsRouter.TlsPort == 0 {
		c.AmsRouter.TlsPort = DefaultTlsPort
	}
	if c.AmsRouter.TlsPort < 0 || c.AmsRouter.TlsPort > 65535 {
		return fmt.Errorf("router: AmsRouter.TlsPort out of range: %d", c.AmsRouter.TlsPort)
	}
	// UdpPort stays 0 when unset: the library is
	// opt-in; cmd/ads-router defaults it to 48899.
	if c.AmsRouter.UdpPort < 0 || c.AmsRouter.UdpPort > 65535 {
		return fmt.Errorf("router: AmsRouter.UdpPort out of range: %d", c.AmsRouter.UdpPort)
	}
	if c.AmsRouter.Tls != nil {
		if err := c.AmsRouter.Tls.ToRuntime().Validate(); err != nil {
			return fmt.Errorf("router: AmsRouter.Tls: %w", err)
		}
	}
	// Secure-only mode needs an inbound TLS identity:
	// without it the router would serve nothing at all.
	if !c.allowUnsecure() && c.AmsRouter.Tls.ToRuntime() == nil {
		return errors.New("router: AmsRouter.Tls is required when AllowUnsecureAds is false")
	}
	// Disabling the TLS listener while unsecure ADS is
	// off would leave the router serving nothing.
	if !c.allowUnsecure() && c.AmsRouter.DisableAdsTlsListening {
		return errors.New("router: DisableAdsTlsListening conflicts with AllowUnsecureAds=false")
	}
	if c.AmsRouter.Logging.Level != "" {
		if _, ok := logging.ParseLevel(c.AmsRouter.Logging.Level); !ok {
			return fmt.Errorf("router: AmsRouter.Logging.Level: unknown %q "+
				"(want Trace, Debug, Information, Warning, Error or Critical)",
				c.AmsRouter.Logging.Level)
		}
	}

	seen := make(map[ads.NetId]string, len(c.AmsRouter.RemoteConnections))
	for i, rc := range c.AmsRouter.RemoteConnections {
		if rc.Address == "" {
			return fmt.Errorf("router: RemoteConnections[%d] (%s): Address is required", i, rc.Name)
		}
		if rc.Type != "TCP_IP" {
			return fmt.Errorf("router: RemoteConnections[%d] (%s): unsupported Type %q (want \"TCP_IP\")",
				i, rc.Name, rc.Type)
		}
		if rc.Tls != nil {
			if err := rc.Tls.ToRuntime().Validate(); err != nil {
				return fmt.Errorf("router: RemoteConnections[%d] (%s): Tls: %w", i, rc.Name, err)
			}
		} else if !c.allowUnsecure() {
			return fmt.Errorf("router: RemoteConnections[%d] (%s): Tls is required when AllowUnsecureAds is false",
				i, rc.Name)
		}
		netId, err := ads.ParseNetId(rc.NetId)
		if err != nil {
			return fmt.Errorf("router: RemoteConnections[%d] (%s): %w", i, rc.Name, err)
		}
		if prev, dup := seen[netId]; dup {
			return fmt.Errorf("router: duplicate NetId %s in RemoteConnections (%s and %s)",
				netId, prev, rc.Name)
		}
		seen[netId] = rc.Name
	}
	return nil
}

// applyDefaults fills the zero-config gaps: Name falls
// back to the local hostname. NetId stays empty; bind()
// derives it from the host at Start.
func (c *RouterConfig) applyDefaults() error {
	if c.AmsRouter.Name != "" {
		return nil
	}
	h, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("router: default Name: %w", err)
	}
	c.AmsRouter.Name = h
	return nil
}

// applyLogging wires AmsRouter.Logging into the router's
// logger: level name plus an optional log file.
func (r *Router) applyLogging(cfg LoggingConfig) error {
	level := slog.LevelError
	if cfg.Level != "" {
		parsed, ok := logging.ParseLevel(cfg.Level)
		if !ok {
			return fmt.Errorf("router: AmsRouter.Logging.Level: unknown %q", cfg.Level)
		}
		level = parsed
	}
	if cfg.File == "" {
		r.log.SetLevel(level)
		return nil
	}
	l, err := logging.OpenFile(cfg.File, level)
	if err != nil {
		return fmt.Errorf("router: log file: %w", err)
	}
	r.log = l
	return nil
}

// NetId parses the router's own NetId.
func (c *RouterConfig) NetId() (ads.NetId, error) {
	return ads.ParseNetId(c.AmsRouter.NetId)
}

// ListenAddress returns the TCP listen address.
func (c *RouterConfig) ListenAddress() string {
	return fmt.Sprintf(":%d", c.AmsRouter.TcpPort)
}

// TlsListenAddress returns the TLS listen address.
func (c *RouterConfig) TlsListenAddress() string {
	return fmt.Sprintf(":%d", c.AmsRouter.TlsPort)
}

// LoadRoutes registers every configured route.
// Dial failures are not fatal; routes re-dial on use.
func (c *RouterConfig) LoadRoutes(r *Router) {
	for _, rc := range c.AmsRouter.RemoteConnections {
		netId, err := ads.ParseNetId(rc.NetId)
		if err != nil {
			continue // unreachable: ParseConfig validated
		}
		if err := r.addRoute(netId, rc.Address, rc.Tls.ToRuntime(), rc.Unidirectional); err != nil {
			r.log.Warn("route dial deferred",
				"netid", netId.String(), "addr", rc.Address, "err", err)
			continue
		}
		r.log.Info("route added", "netid", netId.String(), "addr", rc.Address)
	}
}
