package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestParseNetID(t *testing.T) {
	n, err := parseNetID("192.168.56.1.1.1")
	if err != nil {
		t.Fatalf("parseNetID: %v", err)
	}
	want := [6]byte{192, 168, 56, 1, 1, 1}
	if n != want {
		t.Errorf("got %v, want %v", n, want)
	}
	for _, bad := range []string{"", "1.2.3", "1.2.3.4.5.256", "1.2.3.4.5.x", "-1.2.3.4.5.6"} {
		if _, err := parseNetID(bad); err == nil {
			t.Errorf("parseNetID(%q): want error", bad)
		}
	}
}

func TestNetIDStringRoundTrip(t *testing.T) {
	n, err := parseNetID("10.0.0.1.1.1")
	if err != nil {
		t.Fatalf("parseNetID: %v", err)
	}
	s := netIDString(n[:])
	if s != "10.0.0.1.1.1" {
		t.Errorf("netIDString = %q", s)
	}
	back, err := parseNetID(s)
	if err != nil || back != n {
		t.Errorf("round trip: %v %v, want %v", back, err, n)
	}
}

func TestBuildRequestLayout(t *testing.T) {
	req := buildRequest(svcAddRoute, []byte{1, 2, 3})
	if len(req) != 15 {
		t.Fatalf("len = %d, want 15", len(req))
	}
	if got := binary.LittleEndian.Uint32(req); got != udpCookie {
		t.Errorf("cookie = 0x%08x, want 0x%08x", got, udpCookie)
	}
	if got := binary.LittleEndian.Uint32(req[4:]); got != 0 {
		t.Errorf("invokeId = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(req[8:]); got != svcAddRoute {
		t.Errorf("service = %d, want %d", got, svcAddRoute)
	}
	if !bytes.Equal(req[12:], []byte{1, 2, 3}) {
		t.Errorf("payload = %v", req[12:])
	}
}

func TestAppendTagAndStrTag(t *testing.T) {
	if got := strTag("abc"); !bytes.Equal(got, []byte{'a', 'b', 'c', 0}) {
		t.Errorf("strTag = %v", got)
	}
	b := appendTag(nil, tagRouteName, strTag("abc"))
	want := []byte{12, 0, 4, 0, 'a', 'b', 'c', 0}
	if !bytes.Equal(b, want) {
		t.Errorf("appendTag = %v, want %v", b, want)
	}
}

func TestBuildAddRoutePayloadLayout(t *testing.T) {
	netID := [6]byte{192, 168, 56, 1, 1, 1}
	p := buildAddRoutePayload(netID, "10.0.0.9", "router", "admin", "secret")

	// Source AmsAddr: dest netid + port 0, then tagCount 5.
	if !bytes.Equal(p[:6], netID[:]) {
		t.Errorf("source netid = %v", p[:6])
	}
	if got := binary.LittleEndian.Uint16(p[6:8]); got != 0 {
		t.Errorf("source port = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(p[8:12]); got != 5 {
		t.Errorf("tagCount = %d, want 5", got)
	}

	// Wire order: ROUTENAME, NETID, USERNAME, PASSWORD, COMPUTERNAME.
	tags, err := parseTags(p[12:])
	if err != nil {
		t.Fatalf("parseTags: %v", err)
	}
	want := []udpTag{
		{tagRouteName, strTag("router")},
		{tagNetID, netID[:]},
		{tagUserName, strTag("admin")},
		{tagPassword, strTag("secret")},
		{tagComputerName, strTag("10.0.0.9")},
	}
	if len(tags) != len(want) {
		t.Fatalf("got %d tags, want %d", len(tags), len(want))
	}
	for i, w := range want {
		if tags[i].id != w.id {
			t.Errorf("tag %d: id = %d, want %d", i, tags[i].id, w.id)
		}
		if !bytes.Equal(tags[i].data, w.data) {
			t.Errorf("tag %d: data = %q, want %q", i, tags[i].data, w.data)
		}
	}
}

func TestParseTags(t *testing.T) {
	tags, err := parseTags(nil)
	if len(tags) != 0 || err != nil {
		t.Errorf("empty: %v %v", tags, err)
	}

	b := appendTag(nil, tagResult, []byte{1, 0, 0, 0})
	b = appendTag(b, tagNetID, []byte{1, 2, 3, 4, 5, 6})
	tags, err = parseTags(b)
	if err != nil {
		t.Fatalf("parseTags: %v", err)
	}
	if len(tags) != 2 {
		t.Fatalf("got %d tags, want 2", len(tags))
	}
	if tags[0].id != tagResult || !bytes.Equal(tags[0].data, []byte{1, 0, 0, 0}) {
		t.Errorf("tag 0 = %+v", tags[0])
	}
	if tags[1].id != tagNetID || !bytes.Equal(tags[1].data, []byte{1, 2, 3, 4, 5, 6}) {
		t.Errorf("tag 1 = %+v", tags[1])
	}

	// One intact tag plus a truncated tail: intact tags + error.
	bad := appendTag(nil, tagResult, []byte{7})
	bad = appendTag(bad, 99, []byte{1, 2})
	bad = bad[:len(bad)-1]
	tags, err = parseTags(bad)
	if err == nil {
		t.Error("truncated tag: want error")
	}
	if len(tags) != 1 || tags[0].id != tagResult {
		t.Errorf("partial tags = %+v", tags)
	}
}
