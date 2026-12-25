package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// DefaultTcpPort is the AMS/TCP router port (AdsDef.h: 0xBF02).
const DefaultTcpPort = ads.DefaultRouterPort

// DefaultTlsPort is the AMS/TCP TLS router port for Secure ADS inbound
// connections (SECURE_ADS_SPEC.md §12; TwinCAT uses 8016).
const DefaultTlsPort = 8016

// TlsUserConfig is one inbound-authorized credential pair
// (SECURE_ADS_SPEC.md §12.2 Servers[].AllowedUsers). Plaintext storage is
// documented and user-accepted (§4.2, §13 S4).
type TlsUserConfig struct {
	Username string `json:"Username"`
	Password string `json:"Password"`
}

// TlsConnConfig is the on-disk TLS configuration for an outbound route or
// the inbound listener (SECURE_ADS_SPEC.md §12). It mirrors router.TlsConfig
// but is the JSON-facing shape; ToRuntime converts it.
type TlsConnConfig struct {
	Mode         string          `json:"Mode"`         // "SelfSigned" or "SharedCA"
	Fingerprint  string          `json:"Fingerprint"`  // SelfSigned: expected SHA-256 (hex)
	CertFile     string          `json:"CertFile"`     // PEM client/server cert
	KeyFile      string          `json:"KeyFile"`      // PEM private key
	CaFile       string          `json:"CaFile"`       // PEM CA cert (SharedCA)
	IgnoreCn     bool            `json:"IgnoreCn"`     // skip hostname verification
	Username     string          `json:"Username"`     // optional credential
	Password     string          `json:"Password"`     // optional credential
	Hostname     string          `json:"Hostname"`     // override sent hostname
	AllowedUsers []TlsUserConfig `json:"AllowedUsers"` // inbound-accepted credentials
}

// ToRuntime converts the on-disk config to the runtime *TlsConfig, or nil
// when no TLS is configured (Mode empty).
func (t *TlsConnConfig) ToRuntime() *TlsConfig {
	if t == nil || t.Mode == "" {
		return nil
	}
	rt := &TlsConfig{
		Mode:        t.Mode,
		Fingerprint: t.Fingerprint,
		CertFile:    t.CertFile,
		KeyFile:     t.KeyFile,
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

// RemoteConn is one entry of the router's route table: a remote system
// reachable over TCP_IP.
type RemoteConn struct {
	Name    string         `json:"Name"`          // label
	Address string         `json:"Address"`       // hostname (DNS) or IPv4 dotted-decimal
	NetId   string         `json:"NetId"`         // remote AMS NetId
	Type    string         `json:"Type"`          // "TCP_IP" (the only supported type)
	Tls     *TlsConnConfig `json:"Tls,omitempty"` // Secure ADS: TLS for this route
}

// RouterConfig is the on-disk shape of the router's JSON config file.
type RouterConfig struct {
	AmsRouter struct {
		Name              string         `json:"Name"`
		NetId             string         `json:"NetId"`
		TcpPort           int            `json:"TcpPort"`
		TlsPort           int            `json:"TlsPort"`       // Secure ADS inbound listener (default 8016)
		Tls               *TlsConnConfig `json:"Tls,omitempty"` // inbound listener TLS identity
		RemoteConnections []RemoteConn   `json:"RemoteConnections"`
	} `json:"AmsRouter"`
}

// LoadConfig reads and validates a router config file.
func LoadConfig(path string) (*RouterConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data)
}

// ParseConfig unmarshals and validates router config JSON.
//
// Validation: the router NetId parses strictly; every remote connection
// needs an Address and a strictly-parsing NetId, Type must be "TCP_IP",
// and duplicate remote NetIds are rejected. TcpPort defaults to 48898.
func ParseConfig(data []byte) (*RouterConfig, error) {
	var cfg RouterConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("router: bad config: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// validate checks the config invariants.
func (c *RouterConfig) validate() error {
	if c.AmsRouter.NetId == "" {
		return errors.New("router: AmsRouter.NetId is required")
	}
	if _, err := ads.ParseNetId(c.AmsRouter.NetId); err != nil {
		return fmt.Errorf("router: AmsRouter.NetId: %w", err)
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
	if c.AmsRouter.Tls != nil {
		if err := c.AmsRouter.Tls.ToRuntime().Validate(); err != nil {
			return fmt.Errorf("router: AmsRouter.Tls: %w", err)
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

// NetId parses the router's own NetId (already validated by ParseConfig).
func (c *RouterConfig) NetId() (ads.NetId, error) {
	return ads.ParseNetId(c.AmsRouter.NetId)
}

// ListenAddr returns the TCP listen address ("host:port" form for net.Listen).
func (c *RouterConfig) ListenAddr() string {
	return fmt.Sprintf(":%d", c.AmsRouter.TcpPort)
}

// TlsListenAddr returns the Secure ADS TLS listen address (":" + TlsPort).
func (c *RouterConfig) TlsListenAddr() string {
	return fmt.Sprintf(":%d", c.AmsRouter.TlsPort)
}

// LoadRoutes registers every configured RemoteConnections entry as a route.
// Entries with a Tls block become Secure ADS routes (AddRouteWithTLS). Dial
// failures are not fatal: routes re-dial on first use (see AddRoute).
func (c *RouterConfig) LoadRoutes(r *Router) {
	for _, rc := range c.AmsRouter.RemoteConnections {
		netId, err := ads.ParseNetId(rc.NetId)
		if err != nil {
			continue // unreachable: ParseConfig validated
		}
		_ = r.AddRouteWithTLS(netId, rc.Address, rc.Tls.ToRuntime())
	}
}
