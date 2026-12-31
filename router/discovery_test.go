package router

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Discovery tests: broadcast search requests get a
// host/OS/version response per the plc4x wire format.

// udpTagPair is one id/data tag from a reply.
type udpTagPair struct {
	id   uint16
	data []byte
}

// buildDiscoveryRequest encodes a discovery datagram
// the way plc4x sends it: 24-byte header, no tags.
func buildDiscoveryRequest(reqId uint32, src ads.NetId) []byte {
	b := make([]byte, 0, 24)
	u32 := func(v uint32) {
		var t [4]byte
		binary.LittleEndian.PutUint32(t[:], v)
		b = append(b, t[:]...)
	}
	u16 := func(v uint16) {
		var t [2]byte
		binary.LittleEndian.PutUint16(t[:], v)
		b = append(b, t[:]...)
	}
	u32(udpCookie)
	u32(reqId)
	u32(udpSvcDiscovery)
	b = append(b, src[:]...)
	u16(udpSystemPort)
	u32(0) // no tags
	return b
}

// parseDiscoveryReply checks the response envelope
// against testNetId; it returns the tag count and the
// tag region after the 24-byte header.
func parseDiscoveryReply(t *testing.T, reqId uint32, resp []byte) (int, []byte) {
	t.Helper()
	if len(resp) < udpHeaderLen+udpAmsAddrLen+4 {
		t.Fatalf("reply length = %d, want >= 24", len(resp))
	}
	if got := binary.LittleEndian.Uint32(resp[0:4]); got != udpCookie {
		t.Fatalf("reply cookie = %#x, want %#x", got, udpCookie)
	}
	if got := binary.LittleEndian.Uint32(resp[4:8]); got != reqId {
		t.Fatalf("reply requestId = %d, want %d", got, reqId)
	}
	if got := binary.LittleEndian.Uint32(resp[8:12]); got != udpSvcDiscovery|udpSvcResponse {
		t.Fatalf("reply service = %#x, want %#x", got, udpSvcDiscovery|udpSvcResponse)
	}
	if got := ads.NetId(resp[12:18]); got != testNetId {
		t.Fatalf("reply netId = %v, want %v", got, testNetId)
	}
	if got := binary.LittleEndian.Uint16(resp[18:20]); got != udpSystemPort {
		t.Fatalf("reply port = %d, want %d", got, udpSystemPort)
	}
	return int(binary.LittleEndian.Uint32(resp[20:24])), resp[24:]
}

// walkDiscoveryTags returns the count tags of the tag
// region in wire order, checking the framing.
func walkDiscoveryTags(t *testing.T, count int, region []byte) []udpTagPair {
	t.Helper()
	tags := make([]udpTagPair, 0, count)
	pos := 0
	for i := 0; i < count; i++ {
		if pos+4 > len(region) {
			t.Fatalf("tag %d: truncated header", i)
		}
		id := binary.LittleEndian.Uint16(region[pos : pos+2])
		size := int(binary.LittleEndian.Uint16(region[pos+2 : pos+4]))
		pos += 4
		if size > len(region)-pos {
			t.Fatalf("tag %d: truncated data", i)
		}
		tags = append(tags, udpTagPair{id, region[pos : pos+size]})
		pos += size
	}
	if pos != len(region) {
		t.Fatalf("%d trailing bytes after tags", len(region)-pos)
	}
	return tags
}

// udpExchange sends req on c and returns the reply;
// discovery replies exceed udpRoundTrip's buffer.
func udpExchange(t *testing.T, c net.Conn, req []byte) []byte {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(req); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := make([]byte, 512)
	n, err := c.Read(resp)
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	return resp[:n]
}

// TestParseDiscoveryGolden: the plc4x reference
// request vector parses; the id echoes back.
func TestParseDiscoveryGolden(t *testing.T) {
	// cookie, reqId 0, service 1, netId 10.10.10.1.1.1,
	// port 10000, zero blocks.
	raw, err := hex.DecodeString("0366147100000000010000000a0a0a010101102700000000")
	if err != nil {
		t.Fatal(err)
	}
	id, err := parseDiscovery(raw)
	if err != nil {
		t.Fatalf("parseDiscovery: %v", err)
	}
	if id != 0 {
		t.Fatalf("requestId = %d, want 0", id)
	}
}

// TestParseDiscoveryRejects: short, bad-cookie and
// wrong-service datagrams are refused.
func TestParseDiscoveryRejects(t *testing.T) {
	if _, err := parseDiscovery(make([]byte, 23)); err == nil {
		t.Error("short datagram accepted")
	}
	bad := buildDiscoveryRequest(0, ads.NetId{10, 10, 10, 1, 1, 1})
	binary.LittleEndian.PutUint32(bad[0:4], 0xDEADBEEF)
	if _, err := parseDiscovery(bad); err == nil {
		t.Error("bad cookie accepted")
	}
	svc := buildAddRouteRequest(remoteNetId, "127.0.0.1", "admin", "", "")
	if _, err := parseDiscovery(svc); err == nil {
		t.Error("addroute service accepted as discovery")
	}
}

// TestBuildDiscoveryResponse: the reply carries three
// tags in order: HOST_NAME+NUL, OS_DATA, VERSION.
func TestBuildDiscoveryResponse(t *testing.T) {
	resp := buildDiscoveryResponse(testNetId, 7, "host1", "osdata", "")
	count, region := parseDiscoveryReply(t, 7, resp)
	tags := walkDiscoveryTags(t, count, region)
	if len(tags) != 3 {
		t.Fatalf("tags = %d, want 3", len(tags))
	}
	if tags[0].id != udpTagComputer || string(tags[0].data) != "host1\x00" {
		t.Errorf("tag 0 = %d %q, want HOST_NAME host1+NUL", tags[0].id, tags[0].data)
	}
	if tags[1].id != udpTagOsData || string(tags[1].data) != "osdata" {
		t.Errorf("tag 1 = %d %q, want OS_DATA osdata", tags[1].id, tags[1].data)
	}
	if tags[2].id != udpTagVersion || !bytes.Equal(tags[2].data, routerVersionBlock[:]) {
		t.Errorf("tag 2 = %d %v, want VERSION %v", tags[2].id, tags[2].data, routerVersionBlock)
	}
}

// TestDiscoveryAdvertisesTLSCertFingerprint: a router
// serving Secure ADS appends the cert fingerprint
// (tag 18) so real tooling can pin self-signed routes.
func TestDiscoveryAdvertisesTLSCertFingerprint(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.tlsConfig = &TlsConfig{Mode: "SelfSigned", CertFile: certFile, KeyFile: keyFile}
	r.tlsPort = freeTestPort(t)
	r.EnableUDP("127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })

	wantFP := certFingerprint(t, certFile, keyFile)
	if r.tlsFingerprint != wantFP {
		t.Fatalf("tlsFingerprint = %q, want %q", r.tlsFingerprint, wantFP)
	}

	c, err := net.Dial("udp", r.UDPAddress())
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	req := buildDiscoveryRequest(0, ads.NetId{10, 10, 10, 1, 1, 1})
	count, region := parseDiscoveryReply(t, 0, udpExchange(t, c, req))
	tags := walkDiscoveryTags(t, count, region)
	if len(tags) != 4 {
		t.Fatalf("tags = %d, want 4", len(tags))
	}
	if tags[3].id != udpTagFingerprint {
		t.Fatalf("tag 3 id = %d, want %d (FINGERPRINT)", tags[3].id, udpTagFingerprint)
	}
	if string(tags[3].data) != wantFP {
		t.Fatalf("fingerprint = %q, want %q", string(tags[3].data), wantFP)
	}
}

// TestDiscoveryEndToEnd: a broadcast-shaped request
// gets the host/OS/version response.
func TestDiscoveryEndToEnd(t *testing.T) {
	_, c := startUDPRouter(t)
	req := buildDiscoveryRequest(0, ads.NetId{10, 10, 10, 1, 1, 1})
	count, region := parseDiscoveryReply(t, 0, udpExchange(t, c, req))
	tags := walkDiscoveryTags(t, count, region)
	if len(tags) != 3 {
		t.Fatalf("tags = %d, want 3", len(tags))
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "twincat-go-router"
	}
	if got := string(tags[0].data); got != host+"\x00" {
		t.Errorf("HOST_NAME = %q, want %q+NUL", got, host)
	}
	if !strings.Contains(string(tags[1].data), routerVersion) {
		t.Errorf("OS_DATA = %q, want containing %q", tags[1].data, routerVersion)
	}
	if !bytes.Equal(tags[2].data, routerVersionBlock[:]) {
		t.Errorf("VERSION = %v, want %v", tags[2].data, routerVersionBlock)
	}
}

// TestUDPServiceCoexistence: one socket answers both
// discovery and ADDROUTE datagrams.
func TestUDPServiceCoexistence(t *testing.T) {
	r, c := startUDPRouter(t)
	dresp := udpExchange(t, c, buildDiscoveryRequest(1, ads.NetId{10, 10, 10, 1, 1, 1}))
	parseDiscoveryReply(t, 1, dresp)

	areq := buildAddRouteRequest(remoteNetId, "127.0.0.1", "admin", "", "")
	aresp := udpExchange(t, c, areq)
	if code := parseAddRouteReply(t, areq, aresp); code != 0 {
		t.Fatalf("addroute reply code = %d, want 0", code)
	}
	if got := r.RouteCount(); got != 1 {
		t.Fatalf("RouteCount = %d, want 1", got)
	}
}

// TestUDPEmptyDatagramIgnored: a 0-byte datagram (the
// one that crashed TwinCAT's discovery, advisory
// 2019-004) must not kill the service.
func TestUDPEmptyDatagramIgnored(t *testing.T) {
	_, c := startUDPRouter(t)
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(nil); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	resp := udpExchange(t, c, buildDiscoveryRequest(9, ads.NetId{10, 10, 10, 1, 1, 1}))
	parseDiscoveryReply(t, 9, resp)
}
