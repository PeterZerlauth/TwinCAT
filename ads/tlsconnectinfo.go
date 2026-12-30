package ads

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// TlsConnectInfo wire format (SECURE_ADS_SPEC.md §3).
// 64-byte fixed LE part + optional variable rest.
const (
	// HostnameSize is the fixed-part hostname field size.
	HostnameSize = 32
	// HostnameMax is the maximum hostname length.
	HostnameMax = 1024
	// TlsConnectInfoVersion is the wire format version.
	TlsConnectInfoVersion = 1
)

// TlsConnectInfo flags (u16 bitmask).
const (
	FlagResponse    uint16 = 0x0001 // response flag (required in responses)
	FlagAmsAllowed  uint16 = 0x0002 // AMS allowed (required in responses)
	FlagServerInfo  uint16 = 0x0004 // server info present
	FlagOwnFile     uint16 = 0x0008 // own file
	FlagSelfSigned  uint16 = 0x0010 // self-signed mode
	FlagIPAddress   uint16 = 0x0020 // IP address present
	FlagIgnoreCn    uint16 = 0x0040 // ignore certificate CN
	FlagAddRemote   uint16 = 0x0080 // add remote route
	FlagForcePwdChk uint16 = 0x0100 // force password check
)

// TlsConnectInfo error codes (offset 5 byte).
const (
	TlsErrNone           uint8 = 0 // no error
	TlsErrUnsupportedVer uint8 = 1 // unsupported version
	TlsErrCertMismatch   uint8 = 2 // cert does not match hostname
	TlsErrUnknownCert    uint8 = 3 // unknown certificate
	TlsErrBadUserOrPwd   uint8 = 4 // unknown user or wrong password
)

// TlsConnectInfo is a secure-ADS connection message.
type TlsConnectInfo struct {
	// Flags is the u16 flags bitmask (see Flag* constants).
	Flags uint16
	// Error is the error code (0=none; see TlsErr*).
	Error uint8
	// NetId is the 6-byte AMS NetId.
	NetId [6]byte
	// Username is optional (≤255 bytes incl NUL).
	Username string
	// Password is optional (≤255 bytes incl NUL).
	Password string
	// Hostname is truncated to HostnameMax-1 chars.
	Hostname string
}

// Encode serializes TlsConnectInfo to its wire format.
func (t TlsConnectInfo) Encode() []byte {
	hostname := []byte(t.Hostname)
	if len(hostname) > HostnameMax-1 {
		hostname = hostname[:HostnameMax-1]
	}
	username := []byte(t.Username)
	if len(username) > 254 {
		username = username[:254]
	}
	password := []byte(t.Password)
	if len(password) > 254 {
		password = password[:254]
	}

	// Fixed part (64 bytes).
	fixed := make([]byte, 64)
	// Placeholder for total length (filled below).
	binary.LittleEndian.PutUint16(fixed[0:2], 0)
	binary.LittleEndian.PutUint16(fixed[2:4], t.Flags)
	fixed[4] = TlsConnectInfoVersion
	fixed[5] = t.Error
	copy(fixed[6:12], t.NetId[:])

	// Username/password lengths (incl NUL, 0=none).
	if len(username) > 0 {
		fixed[12] = byte(len(username) + 1)
	} else {
		fixed[12] = 0
	}
	if len(password) > 0 {
		fixed[13] = byte(len(password) + 1)
	} else {
		fixed[13] = 0
	}

	// Hostname length: set only if >32, incl NUL.
	hostnameLen := len(hostname) + 1
	if hostnameLen > HostnameSize {
		binary.LittleEndian.PutUint16(fixed[14:16], uint16(hostnameLen))
	} else {
		binary.LittleEndian.PutUint16(fixed[14:16], 0)
	}

	// Reserved bytes stay zero.

	// Hostname: 32-byte field at offset 32.
	copy(fixed[32:64], hostname)

	// Variable rest: hostname tail + credentials.
	var rest []byte
	if hostnameLen > HostnameSize {
		remainder := hostname[HostnameSize:]
		rest = append(rest, remainder...)
		rest = append(rest, 0)
	}
	if len(username) > 0 {
		rest = append(rest, username...)
		rest = append(rest, 0)
	}
	if len(password) > 0 {
		rest = append(rest, password...)
		rest = append(rest, 0)
	}

	// Total length (fixed + variable); one allocation.
	totalLen := 64 + len(rest)
	binary.LittleEndian.PutUint16(fixed[0:2], uint16(totalLen))

	out := make([]byte, 0, totalLen)
	out = append(out, fixed...)
	return append(out, rest...)
}

// DecodeTlsConnectInfo parses a TlsConnectInfo.
// The caller must pass at least 64 bytes.
func DecodeTlsConnectInfo(b []byte) (TlsConnectInfo, error) {
	if len(b) < 64 {
		return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: buffer too short")
	}

	var t TlsConnectInfo
	t.Flags = binary.LittleEndian.Uint16(b[2:4])
	if b[4] != TlsConnectInfoVersion {
		return TlsConnectInfo{}, fmt.Errorf("ads: TlsConnectInfo: unsupported version %d", b[4])
	}
	t.Error = b[5]
	copy(t.NetId[:], b[6:12])

	// Username length (incl NUL, 0=none).
	userLen := int(b[12])
	pwdLen := int(b[13])
	// Hostname length: set only if >32, incl NUL.
	hostnameLen := int(binary.LittleEndian.Uint16(b[14:16]))

	// Fixed-part hostname: 32 bytes at offset 32.
	hostnameField := b[32:64]
	hostname := string(hostnameField)
	for i, c := range hostnameField {
		if c == 0 {
			hostname = string(hostnameField[:i])
			break
		}
	}

	rest := b[64:]
	restPos := 0

	// Hostname remainder if hostnameLen > 32;
	// hostnameLen includes the NUL, hence -1.
	if hostnameLen > HostnameSize {
		remainderLen := hostnameLen - HostnameSize - 1
		if restPos+remainderLen+1 > len(rest) {
			return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: truncated hostname remainder")
		}
		hostname += string(rest[restPos : restPos+remainderLen])
		restPos += remainderLen
		if restPos < len(rest) && rest[restPos] == 0 {
			restPos++
		}
	}

	if userLen > 0 {
		if restPos+userLen > len(rest) {
			return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: truncated username")
		}
		t.Username = string(rest[restPos : restPos+userLen-1]) // exclude NUL
		restPos += userLen
	}

	if pwdLen > 0 {
		if restPos+pwdLen > len(rest) {
			return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: truncated password")
		}
		t.Password = string(rest[restPos : restPos+pwdLen-1]) // exclude NUL
	}

	t.Hostname = hostname
	return t, nil
}

// ParseHex parses a hex string, case-agnostic.
// Ignores ':' and ' '; used for fingerprints.
func ParseHex(s string) ([]byte, error) {
	var filtered []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ':' || c == ' ' {
			continue
		}
		filtered = append(filtered, c)
	}

	if len(filtered)%2 != 0 {
		return nil, errors.New("ads: ParseHex: odd number of hex digits")
	}

	result := make([]byte, len(filtered)/2)
	for i := 0; i < len(filtered); i += 2 {
		hi := hexDigit(filtered[i])
		lo := hexDigit(filtered[i+1])
		if hi < 0 || lo < 0 {
			return nil, fmt.Errorf("ads: ParseHex: invalid hex digit at position %d", i)
		}
		result[i/2] = byte(hi<<4 | lo)
	}
	return result, nil
}

// hexDigit returns a hex digit's value, or -1.
func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}

// FingerprintMatches compares SHA-256 fingerprints.
// Hex, case-agnostic; must be exactly 32 bytes.
func FingerprintMatches(certSHA256 []byte, configuredHex string) (bool, error) {
	configured, err := ParseHex(configuredHex)
	if err != nil {
		return false, err
	}
	if len(configured) != 32 {
		return false, fmt.Errorf("ads: FingerprintMatches: configured fingerprint must be 32 bytes, got %d", len(configured))
	}
	if len(certSHA256) != 32 {
		return false, fmt.Errorf("ads: FingerprintMatches: cert SHA-256 must be 32 bytes, got %d", len(certSHA256))
	}
	for i := range configured {
		if configured[i] != certSHA256[i] {
			return false, nil
		}
	}
	return true, nil
}
