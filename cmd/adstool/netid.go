// adstool: Go port of the C++ AdsTool CLI.
package main

// netid.go — port of make_AmsNetId / atoi from AdsDef.cpp.

import (
	"math"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// getlineDot emulates std::getline(iss, s, '.'): it consumes characters
// up to and including the next '.'. It succeeds if anything was consumed
// (even a lone delimiter, yielding ""), and fails only at EOF with
// nothing left to consume.
func getlineDot(pos *int, s string) (string, bool) {
	start := *pos
	for *pos < len(s) && s[*pos] != '.' {
		*pos++
	}
	if *pos == start && *pos >= len(s) {
		return "", false
	}
	tok := s[start:*pos]
	if *pos < len(s) {
		*pos++
	}
	return tok, true
}

// atoiC ports atoi: leading whitespace, optional sign, decimal digits;
// no digits -> 0; stops at the first non-digit. Values beyond int64
// clamp (C++ truncates the strtol long to int — divergent only for
// pathological input, invisible after the % 256 below).
func atoiC(s string) int64 {
	i := 0
	for i < len(s) && isSpaceC(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	n, err := strconv.ParseInt(s[start:i], 10, 64)
	if err != nil {
		if neg {
			return math.MinInt64
		}
		return math.MaxInt64
	}
	if neg {
		n = -n
	}
	return n
}

// makeAmsNetId ports make_AmsNetId: read up to 6 dot-separated tokens
// via getline, atoi each mod 256. Fewer than 6 tokens, or a 7th token,
// zeroes the whole NetId.
func makeAmsNetId(addr string) ads.NetId {
	var id ads.NetId
	pos := 0
	i := 0
	for i < 6 {
		tok, ok := getlineDot(&pos, addr)
		if !ok {
			break
		}
		id[i] = uint8(atoiC(tok) % 256)
		i++
	}
	if i != 6 {
		return ads.NetId{}
	}
	if _, ok := getlineDot(&pos, addr); ok {
		return ads.NetId{}
	}
	return id
}
