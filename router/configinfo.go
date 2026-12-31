package router

// RouteInfo describes one configured remote route
// for startup display; it carries no secrets.
type RouteInfo struct {
	Name           string // config label; may be empty
	NetId          string // remote AMS NetId as configured
	Address        string // gateway host or host:port
	Tls            bool   // Secure ADS (TLS) on this route
	Unidirectional bool   // send-only: refuse inbound requests
}

// ConfigInfo snapshots the loaded config for the
// startup banner. It never carries secrets.
type ConfigInfo struct {
	Source     string // config file path; "" = zero-config
	Name       string // router label; hostname when unset
	TcpPort    int    // AMS/TCP listen port
	UdpPort    int    // UDP services port; 0 = disabled
	TlsPort    int    // inbound TLS port; 0 = disabled
	TlsMode    string // inbound TLS mode; "" = off
	SecureOnly bool   // AllowUnsecureAds=false
	DisableTcp bool   // DisableAdsTcpListening: no plain listener
	DisableTls bool   // DisableAdsTlsListening: no Secure ADS listener
	DisableUdp bool   // DisableAdsDiscovery: no UDP discovery
	LogLevel   string // .NET-style name; "" = Information
	LogFile    string // log file; "" = stderr
	Routes     []RouteInfo
}

// ConfigInfo returns the loaded-config snapshot taken
// at NewRouter; it carries no secrets.
func (r *Router) ConfigInfo() ConfigInfo { return r.info }

// configSnapshot builds the startup ConfigInfo from the
// loaded config; secret fields stay out.
func configSnapshot(source string, cfg *RouterConfig, secureOnly bool) ConfigInfo {
	info := ConfigInfo{
		Source:     source,
		Name:       cfg.AmsRouter.Name,
		TcpPort:    cfg.AmsRouter.TcpPort,
		UdpPort:    cfg.AmsRouter.UdpPort,
		TlsPort:    cfg.AmsRouter.TlsPort,
		SecureOnly: secureOnly,
		DisableTcp: cfg.AmsRouter.DisableAdsTcpListening,
		DisableTls: cfg.AmsRouter.DisableAdsTlsListening,
		DisableUdp: cfg.AmsRouter.DisableAdsDiscovery,
		LogLevel:   cfg.AmsRouter.Logging.Level,
		LogFile:    cfg.AmsRouter.Logging.File,
		Routes:     routeInfoList(cfg.AmsRouter.RemoteConnections),
	}
	if cfg.AmsRouter.Tls != nil {
		info.TlsMode = cfg.AmsRouter.Tls.Mode
	}
	return info
}

// routeInfoList snapshots configured routes for
// startup display.
func routeInfoList(rcs []RemoteConn) []RouteInfo {
	out := make([]RouteInfo, 0, len(rcs))
	for _, rc := range rcs {
		out = append(out, RouteInfo{
			Name:           rc.Name,
			NetId:          rc.NetId,
			Address:        rc.Address,
			Tls:            rc.Tls != nil,
			Unidirectional: rc.Unidirectional,
		})
	}
	return out
}
