package main

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

func TestServerInfoRequest(t *testing.T) {
	req := serverInfoRequest()
	if len(req) != 24 {
		t.Fatalf("len %d, want 24", len(req))
	}
	if got := binary.LittleEndian.Uint32(req[0:4]); got != udpCookie {
		t.Errorf("cookie 0x%08X", got)
	}
	if got := binary.LittleEndian.Uint32(req[4:8]); got != 0 {
		t.Errorf("invokeId %d", got)
	}
	if got := binary.LittleEndian.Uint32(req[8:12]); got != udpServiceInfo {
		t.Errorf("serviceId %d", got)
	}
	if got := binary.LittleEndian.Uint32(req[20:24]); got != 0 {
		t.Errorf("tagCount %d", got)
	}
	for i := 12; i < 20; i++ {
		if req[i] != 0 {
			t.Errorf("AmsAddr byte %d = %d, want 0", i, req[i])
		}
	}
}

// fakeServerInfo builds a well-formed SERVERINFO response
// with a computer-name and route-name tag.
func fakeServerInfo(netID [6]byte, port uint16, computer, route string) []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:4], udpCookie)
	binary.LittleEndian.PutUint32(b[8:12], udpResponseBit|udpServiceInfo)
	copy(b[12:18], netID[:])
	binary.LittleEndian.PutUint16(b[18:20], port)
	binary.LittleEndian.PutUint32(b[20:24], 2)
	addTag := func(id uint16, s string) {
		tag := make([]byte, 4+len(s)+1)
		binary.LittleEndian.PutUint16(tag[0:2], id)
		binary.LittleEndian.PutUint16(tag[2:4], uint16(len(s)+1))
		copy(tag[4:], s)
		b = append(b, tag...)
	}
	addTag(udpTagComputerName, computer)
	addTag(udpTagRouteName, route)
	return b
}

func TestParseServerInfoResponse(t *testing.T) {
	var nid [6]byte
	copy(nid[:], []byte{192, 168, 0, 8, 1, 1})
	s, err := parseServerInfoResponse(fakeServerInfo(nid, 851, "TESTPC", "TC3.x64"))
	if err != nil {
		t.Fatal(err)
	}
	if s.NetId != "192.168.0.8.1.1" {
		t.Errorf("netid %q", s.NetId)
	}
	if s.AMSPort != 851 {
		t.Errorf("port %d", s.AMSPort)
	}
	if s.ComputerName != "TESTPC" || s.RouteName != "TC3.x64" {
		t.Errorf("names %q %q", s.ComputerName, s.RouteName)
	}
}

func TestParseServerInfoResponseBadCookie(t *testing.T) {
	data := fakeServerInfo([6]byte{}, 851, "X", "Y")
	data[0] ^= 0xff
	if _, err := parseServerInfoResponse(data); err == nil {
		t.Error("want cookie error")
	}
}

func TestDiscoverLoopback(t *testing.T) {
	// A fake router: answers any UDP request with a
	// well-formed SERVERINFO response.
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			_, src, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var nid [6]byte
			copy(nid[:], []byte{10, 0, 0, 9, 1, 1})
			_, _ = conn.WriteTo(fakeServerInfo(nid, 851, "FAKEPC", "FakeRoute"), src)
		}
	}()

	systems, err := discover([]string{conn.LocalAddr().String()}, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(systems) != 1 {
		t.Fatalf("got %d systems", len(systems))
	}
	if systems[0].NetId != "10.0.0.9.1.1" || systems[0].ComputerName != "FAKEPC" {
		t.Errorf("got %+v", systems[0])
	}
	if !strings.HasPrefix(systems[0].Source, "127.0.0.1:") {
		t.Errorf("source %q", systems[0].Source)
	}
}
