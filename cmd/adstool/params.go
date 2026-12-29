// adstool: Go port of the C++ AdsTool CLI.
package main

// params.go — port of bhf::ParameterList, bhf::Commandline, StringTo and
// std::num_get / std::stoi extraction semantics.

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// parameterOption ports bhf::ParameterOption: a named option value.
type parameterOption struct {
	key    string
	value  string
	isFlag bool
	wasSet bool
}

// parameterList ports bhf::ParameterList: named options + Get access.
type parameterList struct {
	opts map[string]*parameterOption
}

// newParameterList builds a list; duplicate keys keep the first entry
// (mirrors std::map::emplace).
func newParameterList(opts ...parameterOption) *parameterList {
	p := &parameterList{opts: make(map[string]*parameterOption)}
	for _, o := range opts {
		if _, exists := p.opts[o.key]; exists {
			continue
		}
		oo := o
		p.opts[o.key] = &oo
	}
	return p
}

// get ports ParameterList::Get: an unregistered key is a runtime_error.
func (p *parameterList) get(key string) *parameterOption {
	o, ok := p.opts[key]
	if !ok {
		panic(exErr("invalid parameter " + key))
	}
	return o
}

// getString ports Get<std::string>: the raw value ("" when unset).
func (p *parameterList) getString(key string) string {
	return p.get(key).value
}

// getBool ports Get<bool>: true only for the exact value "true".
func (p *parameterList) getBool(key string) bool {
	return p.get(key).value == "true"
}

// getUint ports Get for unsigned ints: an empty value yields def.
func (p *parameterList) getUint(key string, def uint64, bits int) uint64 {
	return stringToUint(p.get(key).value, def, bits)
}

// parse ports ParameterList::Parse: consumes the leading '-' run of args
// and returns how many. An unknown key is a runtime_error; a repeated
// key or a missing value logs and throws an int (unkErr -> exit -1).
func (p *parameterList) parse(args []string) int {
	found := 0
	for found < len(args) && len(args[found]) > 0 && args[found][0] == '-' {
		arg := args[found]
		key, value, hasValue := arg, "", false
		if i := strings.Index(arg, "="); i >= 0 {
			key, value, hasValue = arg[:i], arg[i+1:], true
		}
		o, ok := p.opts[key]
		if !ok {
			panic(exErr("Unknown option '" + key + "'"))
		}
		if o.wasSet {
			logError("Parameter '" + o.key + "' set twice")
			panic(unkErr{})
		}
		found++
		o.wasSet = true
		if o.isFlag {
			o.value = "true"
			continue
		}
		if !hasValue {
			logError("Parameter '" + o.key + "' needs a value")
			panic(unkErr{})
		}
		o.value = value
	}
	return found
}

// commandline ports bhf::Commandline: positional args + option parsing.
type commandline struct {
	argv []string
	pos  int
}

// popCString ports Pop<const char*>: the raw next arg. ok is false only
// when exhausted with an empty errorMessage (usage() exits otherwise).
func (c *commandline) popCString(errorMessage string) (string, bool) {
	if c.pos < len(c.argv) {
		s := c.argv[c.pos]
		c.pos++
		return s, true
	}
	if errorMessage != "" {
		usage(errorMessage)
	}
	return "", false
}

// popString ports Pop<std::string>: the raw next arg as a string.
func (c *commandline) popString(errorMessage string) string {
	s, _ := c.popCString(errorMessage)
	return s
}

// popUint ports Pop<uint32_t>/<uint64_t>: num_get parse of the next arg.
func (c *commandline) popUint(errorMessage string, bits int) uint64 {
	if c.pos < len(c.argv) {
		s := c.argv[c.pos]
		c.pos++
		return stringToUint(s, 0, bits)
	}
	if errorMessage != "" {
		usage(errorMessage)
	}
	return 0
}

// parse ports Commandline::Parse: feeds the remaining args to a list.
func (c *commandline) parse(p *parameterList) {
	c.pos += p.parse(c.argv[c.pos:])
}

// isSpaceC mirrors the isspace set strtol/num_get skip.
func isSpaceC(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

// digitVal returns the digit value of c in base, or -1 if not a digit.
func digitVal(c byte, base int) int {
	var d int
	switch {
	case c >= '0' && c <= '9':
		d = int(c - '0')
	case c >= 'a' && c <= 'f':
		d = int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		d = int(c-'A') + 10
	default:
		return -1
	}
	if d >= base {
		return -1
	}
	return d
}

// scanNum ports the shared num_get integer scan: leading whitespace,
// optional sign, "0x" prefix in hex mode, digit run. overflow marks a
// magnitude beyond the bits-wide type max; acc freezes once set.
func scanNum(s string, hexMode bool, bits int) (acc uint64, overflow, neg, haveDigits bool) {
	i := 0
	for i < len(s) && isSpaceC(s[i]) {
		i++
	}
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	if hexMode && i+1 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') {
		i += 2
	}
	base := uint64(10)
	if hexMode {
		base = 16
	}
	maxV := ^uint64(0) >> (64 - bits)
	start := i
	for i < len(s) {
		d := digitVal(s[i], int(base))
		if d < 0 {
			break
		}
		if overflow || acc > (maxV-uint64(d))/base {
			overflow = true
		}
		if !overflow {
			acc = acc*base + uint64(d)
		}
		i++
	}
	return acc, overflow, neg, i != start
}

// numGetUint ports std::num_get extraction into an unsigned integer:
// no digits -> (0, true); overflow -> (max, true); a negative in-range
// magnitude wraps two's-complement -> (2^bits-mag, false).
func numGetUint(s string, hexMode bool, bits int) (uint64, bool) {
	acc, overflow, neg, haveDigits := scanNum(s, hexMode, bits)
	maxV := ^uint64(0) >> (64 - bits)
	switch {
	case !haveDigits:
		return 0, true
	case overflow || acc > maxV:
		return maxV, true
	case neg:
		return (maxV - acc + 1) & maxV, false
	}
	return acc, false
}

// numGetNum ports num_get for a signed or unsigned integer type: an
// overflow magnitude saturates at the type max (the min for a negative
// signed value) and fails; a negative unsigned magnitude wraps.
func numGetNum(s string, hexMode bool, bits int, signed bool) (uint64, bool) {
	acc, overflow, neg, haveDigits := scanNum(s, hexMode, bits)
	uMax := ^uint64(0) >> (64 - bits)
	if !haveDigits {
		return 0, true
	}
	if signed {
		sMax := uMax >> 1
		switch {
		case neg && (overflow || acc > sMax+1):
			return 1 << (bits - 1), true // saturate at the min
		case neg:
			return (^acc + 1) & uMax, false
		case overflow || acc > sMax:
			return sMax, true
		}
		return acc, false
	}
	switch {
	case overflow || acc > uMax:
		return uMax, true
	case neg:
		return (^acc + 1) & uMax, false
	}
	return acc, false
}

// maxFloat returns the saturating magnitude of a float width.
func maxFloat(bits int) float64 {
	if bits == 32 {
		return math.MaxFloat32
	}
	return math.MaxFloat64
}

// numGetFloat ports num_get for float/double: the hex flag is ignored
// (always decimal); a missing mantissa or dangling exponent fails with
// 0; overflow saturates to +/-max and fails; underflow yields 0.
func numGetFloat(s string, bits int) (float64, bool) {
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
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, true
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		expDigits := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
			expDigits++
		}
		if expDigits == 0 {
			return 0, true // dangling 'e': the value stays 0
		}
		i = j
	}
	v, err := strconv.ParseFloat(s[start:i], bits)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			if neg {
				return -maxFloat(bits), true
			}
			return maxFloat(bits), true
		}
		return 0, true
	}
	return v, false
}

// stringToUint ports StringTo for unsigned ints: empty -> def; a "0x"
// prefix selects hex mode; a num_get failure yields 0, overflow the max.
func stringToUint(s string, def uint64, bits int) uint64 {
	if s == "" {
		return def
	}
	v, _ := numGetUint(s, strings.HasPrefix(s, "0x"), bits)
	return v
}

// stdStoi ports std::stoi: leading whitespace, optional sign, decimal
// digits; trailing garbage is OK; no digits or int32 overflow -> false.
func stdStoi(s string) (int, bool) {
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
		return 0, false
	}
	n, err := strconv.ParseInt(s[start:i], 10, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		n = -n
	}
	if n < math.MinInt32 || n > math.MaxInt32 {
		return 0, false
	}
	return int(n), true
}

// tryStoi16 ports try_stoi<uint16_t>: skip the first char (the ':'),
// std::stoi the rest; any failure yields 0.
func tryStoi16(s string) uint16 {
	if s == "" {
		return 0
	}
	n, ok := stdStoi(s[1:])
	if !ok {
		return 0
	}
	return uint16(n)
}
