// Package ads implements the AMS/ADS wire protocol.
// Shared by client, router and server.
package ads

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// NetId is an AMS NetId: 6 bytes, dot-separated.
type NetId [6]byte

// NetIdLocalhost is the local machine's AMS NetId.
// A router local-dispatch alias; do not modify it.
var NetIdLocalhost = NetId{127, 0, 0, 1, 1, 1}

// ErrInvalidNetId: ParseNetId rejects malformed ids.
var ErrInvalidNetId = errors.New("ads: invalid net id")

// ParseNetId parses a dotted NetId like "1.2.3.4.5.6".
// Strict: 6 segments, each 0..255; else error.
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

// NetIdFromIPv4 builds a NetId from an IPv4 address.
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

// IsZero reports whether the NetId is all zero.
func (n NetId) IsZero() bool {
	return n == NetId{}
}

// MakeAbsolute returns n with system bytes 0..3 when
// n is relative: b0..b3 zero and b4,b5 non-zero.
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
