// Command amsudp exercises AMS router UDP services (SERVERINFO,
// ADDROUTE) over connected UDP sockets. Connected sockets are
// required where replies to unconnected sendto are dropped.
//
// Wire format per internal/third_party/ADS/AdsLib/AdsLib.cpp:
//
//	req:  [cookie u32][invokeId u32][serviceId u32][payload...]
//	resp: [cookie][invokeId][0x80000000|serviceId][AmsAddr 8B]
//	      [tagCount u32][tags: id u16, len u16, data]
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	udpCookie     = 0x71146603
	svcServerInfo = 1
	svcAddRoute   = 6
)

// UDP tag ids (AdsLib.cpp UdpTag enum).
const (
	tagResult       = 1
	tagPassword     = 2
	tagComputerName = 5
	tagNetID        = 7
	tagRouteName    = 12
	tagUserName     = 13
	tagFingerprint  = 18
)

var tagNames = map[uint16]string{
	tagResult:       "RESULT",
	tagPassword:     "PASSWORD",
	tagComputerName: "COMPUTERNAME",
	tagNetID:        "NETID",
	tagRouteName:    "ROUTENAME",
	tagUserName:     "USERNAME",
	tagFingerprint:  "FINGERPRINT",
}

func parseNetID(s string) ([6]byte, error) {
	var n [6]byte
	parts := strings.Split(s, ".")
	if len(parts) != 6 {
		return n, fmt.Errorf("netid needs 6 dot-separated octets: %q", s)
	}
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || v > 255 {
			return n, fmt.Errorf("bad netid octet %q in %q", p, s)
		}
		n[i] = byte(v)
	}
	return n, nil
}

func netIDString(b []byte) string {
	return fmt.Sprintf("%d.%d.%d.%d.%d.%d", b[0], b[1], b[2], b[3], b[4], b[5])
}

// sendReq dials remote, sends req on a connected socket,
// then reads one reply.
func sendReq(remote string, req []byte, wait time.Duration) ([]byte, error) {
	ua, err := net.ResolveUDPAddr("udp", remote)
	if err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp", nil, ua)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(wait))
	if _, err := c.Write(req); err != nil {
		return nil, err
	}
	buf := make([]byte, 2048)
	n, err := c.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func buildRequest(service uint32, payload []byte) []byte {
	b := make([]byte, 0, 12+len(payload))
	b = binary.LittleEndian.AppendUint32(b, udpCookie)
	b = binary.LittleEndian.AppendUint32(b, 0) // invokeId
	b = binary.LittleEndian.AppendUint32(b, service)
	return append(b, payload...)
}

func appendTag(b []byte, id uint16, data []byte) []byte {
	b = binary.LittleEndian.AppendUint16(b, id)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(data)))
	return append(b, data...)
}

func strTag(s string) []byte { return append([]byte(s), 0) }

// udpTag is one decoded tag: id plus its data bytes.
type udpTag struct {
	id   uint16
	data []byte
}

// parseTags decodes [id][len][data] tag entries. A truncated
// trailing tag yields the intact tags plus an error.
func parseTags(b []byte) ([]udpTag, error) {
	var tags []udpTag
	off := 0
	for off+4 <= len(b) {
		id := binary.LittleEndian.Uint16(b[off:])
		l := int(binary.LittleEndian.Uint16(b[off+2:]))
		off += 4
		if off+l > len(b) {
			return tags, fmt.Errorf("truncated tag %d", id)
		}
		tags = append(tags, udpTag{id: id, data: b[off : off+l]})
		off += l
	}
	return tags, nil
}

// decodeTags prints a reply's tag list.
func decodeTags(b []byte) {
	tags, err := parseTags(b)
	for _, t := range tags {
		printTag(t)
	}
	if err != nil {
		fmt.Printf("  %v\n", err)
	}
}

// printTag prints one tag, formatting known ids specially.
func printTag(t udpTag) {
	name, ok := tagNames[t.id]
	if !ok {
		name = fmt.Sprintf("TAG%d", t.id)
	}
	switch {
	case t.id == tagResult && len(t.data) == 4:
		v := binary.LittleEndian.Uint32(t.data)
		fmt.Printf("  %-12s %d (0x%08x)%s\n", name, v, v, resultNote(v))
	case t.id == tagNetID && len(t.data) == 6:
		fmt.Printf("  %-12s %s\n", name, netIDString(t.data))
	default:
		fmt.Printf("  %-12s %q\n", name, t.data)
	}
}

func resultNote(v uint32) string {
	switch v {
	case 0:
		return "  <-- SUCCESS"
	case 4:
		return "  <-- REJECTED (AdsLib reject marker)"
	}
	return ""
}

// dumpHeader validates cookie/invoke/service and prints the
// reply's AmsAddr, tagCount, and tags.
func dumpHeader(label string, resp []byte, wantService uint32) {
	fmt.Printf("%s reply: %d bytes\n", label, len(resp))
	if len(resp) < 20 {
		fmt.Printf("  too short: %x\n", resp)
		return
	}
	cookie := binary.LittleEndian.Uint32(resp)
	invoke := binary.LittleEndian.Uint32(resp[4:])
	service := binary.LittleEndian.Uint32(resp[8:])
	fmt.Printf("  cookie=0x%08x (want 0x%08x) invoke=%d service=0x%08x (want 0x%08x)\n",
		cookie, udpCookie, invoke, service, wantService)
	if cookie != udpCookie {
		fmt.Println("  BAD COOKIE")
		return
	}
	if service != 0x80000000|wantService {
		fmt.Println("  BAD SERVICE ID")
		return
	}
	fmt.Printf("  resp AmsAddr: netid=%s port=%d\n",
		netIDString(resp[12:18]), binary.LittleEndian.Uint16(resp[18:]))
	if len(resp) < 24 {
		fmt.Println("  no tagCount field")
		return
	}
	fmt.Printf("  tagCount=%d\n", binary.LittleEndian.Uint32(resp[20:]))
	decodeTags(resp[24:])
}

func serverinfo(remote string, wait time.Duration) {
	// AdsLib GetRemoteAddress payload: AmsAddr{} + tagCount 0.
	req := buildRequest(svcServerInfo, make([]byte, 12))
	resp, err := sendReq(remote, req, wait)
	if err != nil {
		fmt.Printf("SERVERINFO %s: NO REPLY: %v\n", remote, err)
		os.Exit(1)
	}
	dumpHeader("SERVERINFO", resp, svcServerInfo)
}

// buildAddRoutePayload assembles the ADDROUTE wire payload:
// source AmsAddr, tag count 5, then the five route tags.
func buildAddRoutePayload(destNetID [6]byte, addr, routeName, user, pass string) []byte {
	payload := make([]byte, 0, 128)
	// Source AmsAddr — AdsLib uses AmsAddr{destNetId, 0}.
	payload = append(payload, destNetID[:]...)
	payload = binary.LittleEndian.AppendUint16(payload, 0)
	payload = binary.LittleEndian.AppendUint32(payload, 5) // tagCount
	// Wire order = reverse of AdsLib's prepend order.
	payload = appendTag(payload, tagRouteName, strTag(routeName))
	payload = appendTag(payload, tagNetID, destNetID[:])
	payload = appendTag(payload, tagUserName, strTag(user))
	payload = appendTag(payload, tagPassword, strTag(pass))
	payload = appendTag(payload, tagComputerName, strTag(addr))
	return payload
}

func addroute(remote string, wait time.Duration,
	netidStr, addr, routeName, user, pass string) {
	destNetID, err := parseNetID(netidStr)
	if err != nil {
		fmt.Println("addroute:", err)
		os.Exit(2)
	}
	if routeName == "" {
		routeName = addr // AdsLib fallback
	}
	payload := buildAddRoutePayload(destNetID, addr, routeName, user, pass)

	fmt.Printf("addroute -> %s: netid=%s addr=%s routename=%s user=%s pass=%q\n",
		remote, netidStr, addr, routeName, user, pass)
	resp, err := sendReq(remote, buildRequest(svcAddRoute, payload), wait)
	if err != nil {
		fmt.Printf("  NO REPLY: %v\n", err)
		os.Exit(1)
	}
	dumpHeader("ADDROUTE", resp, svcAddRoute)
}

func main() {
	remote := flag.String("remote", "127.0.0.1:48899", "router UDP endpoint")
	wait := flag.Duration("wait", 5*time.Second, "reply timeout")
	cmd := flag.String("cmd", "serverinfo", "serverinfo|addroute")
	netid := flag.String("netid", "", "route NetId to register (addroute)")
	addr := flag.String("addr", "", "route address/IP (addroute)")
	routeName := flag.String("routename", "", "route name (addroute)")
	user := flag.String("user", "admin", "remote username (addroute)")
	pass := flag.String("pass", "", "remote password (addroute)")
	flag.Parse()

	switch *cmd {
	case "serverinfo":
		serverinfo(*remote, *wait)
	case "addroute":
		addroute(*remote, *wait, *netid, *addr, *routeName, *user, *pass)
	default:
		fmt.Fprintf(os.Stderr, "unknown -cmd %q\n", *cmd)
		os.Exit(2)
	}
}
