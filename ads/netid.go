// Package ads implements the AMS/ADS wire protocol shared by the client,
// router and server: NetIds, addresses, command ids, error codes, frame
// encode/decode and symbol blob parsing. All integers are little-endian on
// the wire.
package ads

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// NetId is an AMS NetId: 6 bytes, formatted as "b0.b1.b2.b3.b4.b5".
type NetId [6]byte

// NetIdLocalhost is the AMS NetId of the local machine, 127.0.0.1.1.1 — the
// Go counterpart of the C++ AdsLib AMSNETID_LOCALHOST. It is the id a local
// router/server registers under and the one a client addresses for a server on
// the same host; it is also exactly what NetIdFromIPv4 produces for the IPv4
// loopback address 127.0.0.1. The router treats it as a local alias: a
// request from a local (non-route) conn addressed to it dispatches locally
// whatever the router's own NetId is, and the alias never applies to frames
// arriving from remote routers (router.resolveTarget). Treat it as a
// constant: do not modify it.
var NetIdLocalhost = NetId{127, 0, 0, 1, 1, 1}

// ErrInvalidNetId is returned by ParseNetId for malformed input.
var ErrInvalidNetId = errors.New("ads: invalid net id")

// ParseNetId parses a dotted NetId such as "192.168.0.2.1.1".
//
// It is strict: exactly 6 non-empty decimal segments, each in 0..255, no
// sign, no whitespace. Any deviation returns ErrInvalidNetId. (The C++
// reference silently resets malformed ids to all-zero; we control both ends,
// so we surface the mistake instead.)
func ParseNetId(s string) (NetId, error) {
	var n NetId
	parts := strings.Split(s, ".")
	if len(parts) != 6 {
		return n, fmt.Errorf("%w: %q: expected 6 segments, got %d",
			ErrInvalidNetId, s, len(parts))
	}
	for i, part := range parts {
		v, err := strconv.ParseUint(part, 10, 8)
		if err != nil {
			return n, fmt.Errorf("%w: %q: bad segment %d: %q",
				ErrInvalidNetId, s, i, part)
		}
		n[i] = byte(v)
	}
	return n, nil
}

// String formats the NetId as "b0.b1.b2.b3.b4.b5".
func (n NetId) String() string {
	return fmt.Sprintf("%d.%d.%d.%d.%d.%d",
		n[0], n[1], n[2], n[3], n[4], n[5])
}

// NetIdFromIPv4 builds a NetId from an IPv4 address in network order,
// following the TwinCAT convention b4=1, b5=1.
func NetIdFromIPv4(u32 uint32) NetId {
	var n NetId
	n[0] = byte(u32 >> 24)
	n[1] = byte(u32 >> 16)
	n[2] = byte(u32 >> 8)
	n[3] = byte(u32)
	n[4] = 1
	n[5] = 1
	return n
}

// IsZero reports whether the NetId is the all-zero (unset) id.
func (n NetId) IsZero() bool {
	return n == NetId{}
}

// MakeAbsolute returns a copy of n with the system NetId's first 4 bytes
// substituted in, but only when n looks relative: b0..b3 all zero while
// b4 and b5 are both non-zero (mirrors the C++ makeAbsolute).
func (n NetId) MakeAbsolute(system NetId) NetId {
	if n[0] != 0 || n[1] != 0 || n[2] != 0 || n[3] != 0 {
		return n
	}
	if n[4] == 0 || n[5] == 0 {
		return n
	}
	out := n
	out[0] = system[0]
	out[1] = system[1]
	out[2] = system[2]
	out[3] = system[3]
	return out
}
