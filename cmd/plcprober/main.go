// Command plcprober runs read-only probes against a
// real TwinCAT PLC and writes a markdown report.
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// config holds every flag the probe accepts.
type config struct {
	router     string
	netID      string // "auto" targets the router's NetId
	port       int
	timeout    time.Duration
	read       []string
	out        string
	verbose    bool
	discover   bool
	broadcast  string
	direct     bool   // no PortConnect; real-router mode
	localNetID string // source NetId claimed in direct mode
	localPort  int    // source port claimed in direct mode
}

func main() {
	cfg := parseFlags()
	var res *probeResult
	if cfg.discover {
		res = runDiscovery(cfg)
	} else {
		res = runProbe(cfg)
	}
	text := renderReport(res)
	fmt.Print(text)
	if err := os.WriteFile(cfg.out, []byte(text), 0o644); err != nil {
		fatalf("write %s: %v", cfg.out, err)
	}
	if res.verdict == "FAILED" {
		os.Exit(1)
	}
}

func parseFlags() *config {
	router := flag.String("router", "192.168.0.8:48898", "AMS router host:port")
	netID := flag.String("netid", "auto", `target AMS NetId, or "auto"`)
	port := flag.Int("port", 851, "target AMS port (PLC runtime)")
	timeout := flag.Duration("timeout", 5*time.Second, "per-op timeout")
	read := flag.String("read", "", "comma-separated symbols to read")
	out := flag.String("out", "report.md", "markdown report output file")
	verbose := flag.Bool("v", false, "log the ADS protocol")
	discover := flag.Bool("discover", false, "UDP broadcast discovery instead of the TCP probe")
	broadcast := flag.String("broadcast", "255.255.255.255:48899", "discovery broadcast target")
	direct := flag.Bool("direct", false, "skip PortConnect; claim -localams on a real router")
	localams := flag.String("localams", "", "source AMS NetId to claim in direct mode")
	localport := flag.Int("localport", 30000, "source AMS port to claim in direct mode")
	flag.Parse()

	if *direct {
		if *localams == "" {
			fatalf("-direct needs -localams <netid>")
		}
		if _, err := ads.ParseNetId(*localams); err != nil {
			fatalf("localams %q: %v", *localams, err)
		}
		if *netID == "auto" {
			fatalf("-direct needs an explicit -netid (no PortConnect to auto-detect)")
		}
	}

	if *port < 1 || *port > 65535 {
		fatalf("port %d out of range", *port)
	}
	cfg := &config{
		router:     hostPort(*router),
		netID:      strings.TrimSpace(*netID),
		port:       *port,
		timeout:    *timeout,
		out:        *out,
		verbose:    *verbose,
		discover:   *discover,
		broadcast:  *broadcast,
		direct:     *direct,
		localNetID: strings.TrimSpace(*localams),
		localPort:  *localport,
	}
	if _, _, err := net.SplitHostPort(cfg.broadcast); err != nil {
		cfg.broadcast = net.JoinHostPort(cfg.broadcast, strconv.Itoa(udpPort))
	}
	if cfg.netID != "auto" {
		if _, err := ads.ParseNetId(cfg.netID); err != nil {
			fatalf("netid %q: %v", cfg.netID, err)
		}
	}
	for _, s := range strings.Split(*read, ",") {
		if s = strings.TrimSpace(s); s != "" {
			cfg.read = append(cfg.read, s)
		}
	}
	return cfg
}

// hostPort appends the default router port when the
// address omits it, mirroring client.dialGateway.
func hostPort(addr string) string {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return net.JoinHostPort(addr, strconv.Itoa(ads.DefaultRouterPort))
	}
	return addr
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "plcprober: "+format+"\n", args...)
	os.Exit(2)
}

// probeResult is everything renderReport needs.
type probeResult struct {
	when        time.Time
	router      string
	routerNetID string // discovered via PortConnect; "" if unknown
	target      string // effective target as printed
	port        int
	connected   bool
	failures    int
	sections    []section
	notes       []string
	verdict     string // OK, PARTIAL, or FAILED
	discovery   bool
	header      []string // custom header lines (discovery mode)
}

// section is one titled block of the report.
type section struct {
	title string
	body  string
}

// runProbe executes the full read-only probe and
// collects everything into a probeResult.
func runProbe(cfg *config) *probeResult {
	res := &probeResult{
		when:    time.Now(),
		router:  cfg.router,
		port:    cfg.port,
		target:  cfg.netID,
		verdict: "FAILED",
	}

	// The PortConnect handshake reveals the router's own
	// NetId — the usual NetId of a same-machine PLC runtime.
	// Direct mode skips it: real routers reject PortConnect.
	if !cfg.direct {
		if nid, err := discoverRouterNetID(cfg.router, cfg.timeout); err == nil {
			res.routerNetID = nid.String()
			if cfg.netID == "auto" {
				res.target = nid.String() + " (auto)"
			}
		} else {
			res.notes = append(res.notes,
				fmt.Sprintf("router NetId discovery failed: %v", err))
			if cfg.netID == "auto" {
				res.target = "(router NetId — discovery failed)"
			}
		}
	}

	var c *client.Client
	var err error
	if cfg.direct {
		nid, perr := ads.ParseNetId(cfg.localNetID)
		if perr != nil {
			res.notes = append(res.notes, fmt.Sprintf("localams: %v", perr))
			return res
		}
		res.notes = append(res.notes, fmt.Sprintf(
			"direct mode: claimed %s:%d on the real router", nid, cfg.localPort))
		c, err = client.DialDirectTimeout(cfg.router, nid, uint16(cfg.localPort), cfg.timeout)
	} else {
		c, err = client.DialTimeout(cfg.router, cfg.timeout)
	}
	if err != nil {
		res.notes = append(res.notes, fmt.Sprintf("dial router: %v", err))
		return res
	}
	defer c.Close()
	c.Logging(cfg.verbose)

	// Connect("") binds the router's own NetId as target.
	bind := ""
	if cfg.netID != "auto" {
		bind = cfg.netID
	}
	if err := c.Connect(bind, uint16(cfg.port)); err != nil {
		res.notes = append(res.notes, fmt.Sprintf("connect: %v", err))
		return res
	}
	res.connected = true

	probeState(c, res)
	probeDeviceInfo(c, res)
	probeSymbols(c, res)
	if len(cfg.read) > 0 {
		probeValues(c, res, cfg.read)
	}

	res.verdict = "OK"
	if res.failures > 0 {
		res.verdict = "PARTIAL"
	}
	return res
}

// discoverRouterNetID performs a raw PortConnect exchange
// and returns the router's own NetId. Best-effort.
func discoverRouterNetID(router string, timeout time.Duration) (ads.NetId, error) {
	conn, err := net.DialTimeout("tcp", router, timeout)
	if err != nil {
		return ads.NetId{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(ads.EncodePortConnectRequest()); err != nil {
		return ads.NetId{}, err
	}
	buf := make([]byte, ads.PortConnectResponseSize)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return ads.NetId{}, err
	}
	netID, _, err := ads.ParsePortConnectResponse(buf)
	return netID, err
}

// probeState reads and renders the device state.
func probeState(c *client.Client, res *probeResult) {
	st, err := c.ReadState()
	if err != nil {
		res.failures++
		res.sections = append(res.sections,
			section{"Device state", "ERROR: " + err.Error()})
		return
	}
	body := fmt.Sprintf("- AdsState: %d (%s)\n- DevState: %d (%s)",
		st.AdsState, stateName(st.AdsState),
		st.DevState, stateName(st.DevState))
	res.sections = append(res.sections, section{"Device state", body})
}

// stateNames maps ADSSTATE codes to names (AdsDef.h).
var stateNames = map[uint16]string{
	ads.StateInvalid:  "Invalid",
	ads.StateIdle:     "Idle",
	ads.StateReset:    "Reset",
	ads.StateInit:     "Init",
	ads.StateStart:    "Start",
	ads.StateRun:      "Run",
	ads.StateStop:     "Stop",
	ads.StateSaveCfg:  "SaveCfg",
	ads.StateLoadCfg:  "LoadCfg",
	ads.StateError:    "Error",
	ads.StateShutdown: "Shutdown",
	ads.StateSuspend:  "Suspend",
	ads.StateResume:   "Resume",
	ads.StateConfig:   "Config",
	ads.StateReconfig: "Reconfig",
}

// stateName renders a state code, or "Unknown(n)".
func stateName(s uint16) string {
	if n, ok := stateNames[s]; ok {
		return n
	}
	return fmt.Sprintf("Unknown(%d)", s)
}

// probeDeviceInfo reads and renders the device identity.
func probeDeviceInfo(c *client.Client, res *probeResult) {
	di, err := c.ReadDeviceInfo()
	if err != nil {
		res.failures++
		res.sections = append(res.sections,
			section{"Device info", "ERROR: " + err.Error()})
		return
	}
	body := fmt.Sprintf("- Name: %s\n- Version: %d\n- Revision: %d\n- Build: %d",
		di.Name, di.Version, di.Revision, di.Build)
	res.sections = append(res.sections, section{"Device info", body})
}

// maxSymbolRows caps the rendered symbol table.
const maxSymbolRows = 500

// probeSymbols lists and renders the symbol table.
func probeSymbols(c *client.Client, res *probeResult) {
	entries, err := c.ListSymbols()
	if err != nil {
		res.failures++
		res.sections = append(res.sections,
			section{"Symbol table", "ERROR: " + err.Error()})
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name < entries[j].Name
	})
	var b strings.Builder
	fmt.Fprintf(&b, "%d symbols\n\n", len(entries))
	fmt.Fprintf(&b, "| Name | Type | DataType | Size | IGroup | IOffset | Flags |\n")
	fmt.Fprintf(&b, "|---|---|---|---|---|---|---|\n")
	shown := entries
	if len(shown) > maxSymbolRows {
		shown = shown[:maxSymbolRows]
	}
	for _, e := range shown {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | 0x%08X | 0x%08X | 0x%08X |\n",
			e.Name, e.Type, ads.DataTypeName(e.DataType), e.Size,
			e.IGroup, e.IOffset, e.Flags)
	}
	if len(entries) > maxSymbolRows {
		fmt.Fprintf(&b, "\n(showing first %d of %d)\n",
			maxSymbolRows, len(entries))
	}
	res.sections = append(res.sections, section{"Symbol table", b.String()})
}

// probeValues reads the -read symbols and renders them.
func probeValues(c *client.Client, res *probeResult, names []string) {
	var b strings.Builder
	fmt.Fprintf(&b, "| Symbol | Value |\n|---|---|\n")
	for _, name := range names {
		v, err := c.ReadAny(name)
		if err != nil {
			res.failures++
			fmt.Fprintf(&b, "| %s | ERROR: %v |\n", name, err)
			continue
		}
		fmt.Fprintf(&b, "| %s | %s |\n", name, formatValue(v))
	}
	res.sections = append(res.sections, section{"Symbol values", b.String()})
}

// formatValue renders a decoded symbol value.
func formatValue(v any) string {
	if raw, ok := v.([]byte); ok {
		return "`" + hex.EncodeToString(raw) + "`"
	}
	return fmt.Sprint(v)
}

// renderReport assembles the full markdown report.
func renderReport(res *probeResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# plcprober report — READ-ONLY\n\n")
	fmt.Fprintf(&b, "- Time: %s\n", res.when.Format(time.RFC3339))
	if len(res.header) > 0 {
		for _, h := range res.header {
			fmt.Fprintf(&b, "%s\n", h)
		}
	} else {
		fmt.Fprintf(&b, "- Router: %s\n", res.router)
		if res.routerNetID != "" {
			fmt.Fprintf(&b, "- Router NetId (PortConnect): %s\n", res.routerNetID)
		}
		fmt.Fprintf(&b, "- Target: %s port %d\n", res.target, res.port)
	}
	fmt.Fprintf(&b, "- Result: %s\n", res.verdict)
	if len(res.notes) > 0 {
		fmt.Fprintf(&b, "\n## Notes\n\n")
		for _, n := range res.notes {
			fmt.Fprintf(&b, "- %s\n", n)
		}
	}
	for _, s := range res.sections {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", s.title, s.body)
	}
	return b.String()
}
