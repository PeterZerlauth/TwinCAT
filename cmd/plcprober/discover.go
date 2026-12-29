// Discovery: AMS UDP broadcast search (SERVERINFO) on
// port 48899, per the vendored AdsLib reference.
package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// AMS UDP discovery constants (AdsLib.cpp SendRecv).
const (
	udpCookie      = 0x71146603
	udpServiceInfo = 1 // SERVERINFO
	udpResponseBit = 0x80000000
	udpPort        = 48899
)

// UDP tag IDs carried in SERVERINFO responses (UdpTag).
const (
	udpTagComputerName = 5
	udpTagNetId        = 7
	udpTagRouteName    = 12
)

// serverInfoRequest builds the 24-byte SERVERINFO request:
// cookie, invokeId, serviceId, zero AmsAddr, tagCount.
func serverInfoRequest() []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:4], udpCookie)
	binary.LittleEndian.PutUint32(b[4:8], 0) // invokeId
	binary.LittleEndian.PutUint32(b[8:12], udpServiceInfo)
	// b[12:20] stays zero: the zero AmsAddr.
	binary.LittleEndian.PutUint32(b[20:24], 0) // tagCount
	return b
}

// discoveredSystem is one AMS system found by discovery.
type discoveredSystem struct {
	Source       string
	NetId        string
	AMSPort      uint16
	ComputerName string
	RouteName    string
}

// parseServerInfoResponse decodes one UDP response.
func parseServerInfoResponse(data []byte) (discoveredSystem, error) {
	var s discoveredSystem
	if len(data) < 24 {
		return s, fmt.Errorf("response too short (%d bytes)", len(data))
	}
	if got := binary.LittleEndian.Uint32(data[0:4]); got != udpCookie {
		return s, fmt.Errorf("bad cookie 0x%08X", got)
	}
	if got := binary.LittleEndian.Uint32(data[4:8]); got != 0 {
		return s, fmt.Errorf("bad invokeId %d", got)
	}
	if got := binary.LittleEndian.Uint32(data[8:12]); got != udpResponseBit|udpServiceInfo {
		return s, fmt.Errorf("bad serviceId 0x%08X", got)
	}
	var nid ads.NetId
	copy(nid[:], data[12:18])
	s.NetId = nid.String()
	s.AMSPort = binary.LittleEndian.Uint16(data[18:20])

	count := int(binary.LittleEndian.Uint32(data[20:24]))
	off := 24
	for i := 0; i < count && off+4 <= len(data); i++ {
		tag := binary.LittleEndian.Uint16(data[off : off+2])
		l := int(binary.LittleEndian.Uint16(data[off+2 : off+4]))
		off += 4
		if off+l > len(data) {
			break
		}
		val := strings.TrimRight(string(data[off:off+l]), "\x00")
		off += l
		switch tag {
		case udpTagComputerName:
			s.ComputerName = val
		case udpTagRouteName:
			s.RouteName = val
		}
	}
	return s, nil
}

// runDiscovery performs the UDP broadcast search.
func runDiscovery(cfg *config) *probeResult {
	targets := discoveryTargets(cfg)
	res := &probeResult{
		when:      time.Now(),
		verdict:   "FAILED",
		discovery: true,
		header: []string{
			"- Mode: broadcast discovery (AMS UDP :" + strconv.Itoa(udpPort) + ")",
			"- Targets: " + strings.Join(targets, ", "),
			fmt.Sprintf("- Wait: %s", cfg.timeout),
		},
	}
	systems, err := discover(targets, cfg.timeout)
	if err != nil {
		res.notes = append(res.notes, err.Error())
		return res
	}
	if len(systems) == 0 {
		res.notes = append(res.notes,
			"no AMS systems responded — nothing on these networks runs a TwinCAT router (or UDP :48899 is filtered)")
		return res
	}
	res.verdict = "OK"
	var b strings.Builder
	fmt.Fprintf(&b, "%d system(s) responded\n\n", len(systems))
	fmt.Fprintf(&b, "| Source | AMS NetId | Port | Computer name | Route name |\n")
	fmt.Fprintf(&b, "|---|---|---|---|---|\n")
	for _, s := range systems {
		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s |\n",
			s.Source, s.NetId, s.AMSPort, s.ComputerName, s.RouteName)
	}
	res.sections = append(res.sections, section{"Discovered AMS systems", b.String()})
	return res
}

// discover sends the SERVERINFO request to every target
// and collects responses until the wait deadline.
func discover(targets []string, wait time.Duration) ([]discoveredSystem, error) {
	conn, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		return nil, fmt.Errorf("listen udp: %w", err)
	}
	defer conn.Close()
	enableBroadcast(conn)

	req := serverInfoRequest()
	sent := 0
	for _, t := range targets {
		addr, err := net.ResolveUDPAddr("udp4", t)
		if err != nil {
			continue
		}
		if _, err := conn.WriteTo(req, addr); err == nil {
			sent++
		}
	}
	if sent == 0 {
		return nil, fmt.Errorf("could not send to any target")
	}

	_ = conn.SetReadDeadline(time.Now().Add(wait))
	seen := map[string]bool{}
	var out []discoveredSystem
	buf := make([]byte, 2048)
	for {
		n, src, err := conn.ReadFrom(buf)
		if err != nil {
			break // deadline: the discovery window is over
		}
		s, err := parseServerInfoResponse(buf[:n])
		if err != nil {
			continue // not a SERVERINFO response; ignore
		}
		key := s.NetId + "|" + src.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		s.Source = src.String()
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NetId < out[j].NetId })
	return out, nil
}

// discoveryTargets lists the UDP targets: the -broadcast
// address, every interface's directed broadcast, and a
// unicast to the configured router host.
func discoveryTargets(cfg *config) []string {
	set := map[string]bool{}
	var out []string
	add := func(addr string) {
		if addr != "" && !set[addr] {
			set[addr] = true
			out = append(out, addr)
		}
	}
	add(cfg.broadcast)
	for _, t := range directedBroadcasts() {
		add(t)
	}
	if host, _, err := net.SplitHostPort(cfg.router); err == nil {
		add(net.JoinHostPort(host, strconv.Itoa(udpPort)))
	}
	return out
}

// directedBroadcasts returns host:48899 for every IPv4
// interface's subnet-directed broadcast address.
func directedBroadcasts() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil || len(ipnet.Mask) != 4 {
				continue
			}
			ip := ipnet.IP.To4()
			if ip.IsLoopback() {
				continue
			}
			bc := make(net.IP, 4)
			for i := range bc {
				bc[i] = ip[i] | ^ipnet.Mask[i]
			}
			if bc.Equal(net.IPv4bcast) {
				continue // covered by the limited broadcast
			}
			out = append(out, net.JoinHostPort(bc.String(), strconv.Itoa(udpPort)))
		}
	}
	return out
}
