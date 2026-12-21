package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// DefaultTcpPort is the AMS/TCP router port (AdsDef.h: 0xBF02).
const DefaultTcpPort = ads.RouterPort

// RemoteConn is one entry of the router's route table: a remote system
// reachable over TCP_IP.
type RemoteConn struct {
	Name    string `json:"Name"`    // label
	Address string `json:"Address"` // hostname (DNS) or IPv4 dotted-decimal
	NetId   string `json:"NetId"`   // remote AMS NetId
	Type    string `json:"Type"`    // "TCP_IP" (the only supported type)
}

// RouterConfig is the on-disk shape of the router's JSON config file.
type RouterConfig struct {
	AmsRouter struct {
		Name              string       `json:"Name"`
		NetId             string       `json:"NetId"`
		TcpPort           int          `json:"TcpPort"`
		RemoteConnections []RemoteConn `json:"RemoteConnections"`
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

	seen := make(map[ads.NetId]string, len(c.AmsRouter.RemoteConnections))
	for i, rc := range c.AmsRouter.RemoteConnections {
		if rc.Address == "" {
			return fmt.Errorf("router: RemoteConnections[%d] (%s): Address is required", i, rc.Name)
		}
		if rc.Type != "TCP_IP" {
			return fmt.Errorf("router: RemoteConnections[%d] (%s): unsupported Type %q (want \"TCP_IP\")",
				i, rc.Name, rc.Type)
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

// SeedRoutes registers every configured RemoteConnections entry as a route.
// Dial failures are not fatal: routes re-dial on first use (see AddRoute).
func (c *RouterConfig) SeedRoutes(r *Router) {
	for _, rc := range c.AmsRouter.RemoteConnections {
		netId, err := ads.ParseNetId(rc.NetId)
		if err != nil {
			continue // unreachable: ParseConfig validated
		}
		_ = r.AddRoute(netId, rc.Address)
	}
}
