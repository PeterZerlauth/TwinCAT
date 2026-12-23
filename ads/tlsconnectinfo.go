package ads

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// TlsConnectInfo wire format (SECURE_ADS_SPEC.md §3): fixed 64-byte
// little-endian part plus optional variable rest. Version=1.
//
// Fixed-part layout (64 bytes, LE):
//
//	0  u16  total length (fixed + variable)
//	2  u16  flags bitmask
//	4  u8   version (=1)
//	5  u8   error code (0=none)
//	6  6B   AmsNetId
//	12 u8   username length incl NUL (0=none)
//	13 u8   password length
//	14 u16  hostnameLength (set ONLY if hostname>32, length incl NUL)
//	16  16B reserved
//	32  32B hostname (first 32 bytes, NUL-terminated within field)
//
// Variable rest (when hostnameLength>32 OR credentials present):
//  1. hostname remainder + NUL
//  2. username + NUL
//  3. password + NUL
//
// Each credential length ≤0xFF incl NUL. Encoding truncates hostname to
// HOSTNAME_MAX-1 chars. Decoding reads fixed part then strnlen's the
// 32-byte hostname field.
const (
	// HostnameSize is the fixed-part hostname field size (SECURE_ADS_SPEC.md §3).
	HostnameSize = 32
	// HostnameMax is the maximum hostname length (SECURE_ADS_SPEC.md §3).
	HostnameMax = 1024
	// TlsConnectInfoVersion is the wire format version (SECURE_ADS_SPEC.md §3).
	TlsConnectInfoVersion = 1
)

// TlsConnectInfo flags (u16 bitmask, SECURE_ADS_SPEC.md §3).
const (
	FlagResponse    uint16 = 0x0001 // response flag (required in responses)
	FlagAmsAllowed  uint16 = 0x0002 // AMS allowed (required in responses)
	FlagServerInfo  uint16 = 0x0004 // server info present
	FlagOwnFile     uint16 = 0x0008 // own file
	FlagSelfSigned  uint16 = 0x0010 // self-signed mode
	FlagIPAddr      uint16 = 0x0020 // IP address present
	FlagIgnoreCn    uint16 = 0x0040 // ignore certificate CN
	FlagAddRemote   uint16 = 0x0080 // add remote route
	FlagForcePwdChk uint16 = 0x0100 // force password check
)

// TlsConnectInfo error codes (byte at offset 5, SECURE_ADS_SPEC.md §3).
const (
	TlsErrNone           uint8 = 0 // no error
	TlsErrUnsupportedVer uint8 = 1 // unsupported version
	TlsErrCertMismatch   uint8 = 2 // cert does not match hostname
	TlsErrUnknownCert    uint8 = 3 // unknown certificate
	TlsErrBadUserOrPwd   uint8 = 4 // unknown user or wrong password
)

// TlsConnectInfo is the secure-ADS connection request/response structure
// (SECURE_ADS_SPEC.md §3). Encoded as 64-byte fixed LE part + variable rest.
type TlsConnectInfo struct {
	// Flags is the u16 flags bitmask (see Flag* constants).
	Flags uint16
	// Error is the error code (0=none, see TlsErr* constants).
	Error uint8
	// NetId is the 6-byte AMS NetId.
	NetId [6]byte
	// Username is the optional username (≤255 bytes incl NUL).
	Username string
	// Password is the optional password (≤255 bytes incl NUL).
	Password string
	// Hostname is the hostname (≤1023 chars, truncated to HOSTNAME_MAX-1).
	Hostname string
}

// Encode serializes TlsConnectInfo to the wire format (64B fixed + variable).
// Returns the encoded bytes.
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

	// Hostname length (set ONLY if >32, length incl NUL).
	hostnameLen := len(hostname) + 1
	if hostnameLen > HostnameSize {
		binary.LittleEndian.PutUint16(fixed[14:16], uint16(hostnameLen))
	} else {
		binary.LittleEndian.PutUint16(fixed[14:16], 0)
	}

	// Reserved (16 bytes at offset 16).
	// (already zero)

	// Hostname (32 bytes at offset 32, NUL-terminated within field).
	copy(fixed[32:64], hostname)

	// Variable rest: hostname remainder (if >32) + username + password.
	var rest []byte
	if hostnameLen > HostnameSize {
		// Hostname remainder (bytes 32..hostnameLen-1) + NUL.
		remainder := hostname[HostnameSize:]
		rest = append(rest, remainder...)
		rest = append(rest, 0) // NUL
	}
	if len(username) > 0 {
		rest = append(rest, username...)
		rest = append(rest, 0) // NUL
	}
	if len(password) > 0 {
		rest = append(rest, password...)
		rest = append(rest, 0) // NUL
	}

	// Total length (fixed + variable).
	totalLen := 64 + len(rest)
	binary.LittleEndian.PutUint16(fixed[0:2], uint16(totalLen))

	return append(fixed, rest...)
}

// DecodeTlsConnectInfo parses a TlsConnectInfo from wire format bytes.
// Returns the parsed structure. The caller must ensure at least 64 bytes.
func DecodeTlsConnectInfo(b []byte) (TlsConnectInfo, error) {
	if len(b) < 64 {
		return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: buffer too short")
	}

	var t TlsConnectInfo
	t.Flags = binary.LittleEndian.Uint16(b[2:4])
	// Version check (offset 4).
	if b[4] != TlsConnectInfoVersion {
		return TlsConnectInfo{}, fmt.Errorf("ads: TlsConnectInfo: unsupported version %d", b[4])
	}
	t.Error = b[5]
	copy(t.NetId[:], b[6:12])

	// Username length (incl NUL, 0=none).
	userLen := int(b[12])
	// Password length.
	pwdLen := int(b[13])
	// Hostname length (set ONLY if >32, length incl NUL).
	hostnameLen := int(binary.LittleEndian.Uint16(b[14:16]))

	// Parse fixed-part hostname (32 bytes, NUL-terminated within field).
	hostnameField := b[32:64]
	hostname := string(hostnameField)
	// Trim at first NUL if present.
	for i, c := range hostnameField {
		if c == 0 {
			hostname = string(hostnameField[:i])
			break
		}
	}

	// Variable rest starts at offset 64.
	rest := b[64:]
	restPos := 0

	// Hostname remainder (if hostnameLen > 32).
	// hostnameLen includes the NUL terminator, so the remainder is (hostnameLen - HostnameSize - 1) bytes.
	if hostnameLen > HostnameSize {
		remainderLen := hostnameLen - HostnameSize - 1
		if restPos+remainderLen+1 > len(rest) {
			return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: truncated hostname remainder")
		}
		hostname += string(rest[restPos : restPos+remainderLen])
		restPos += remainderLen
		// Skip NUL.
		if restPos < len(rest) && rest[restPos] == 0 {
			restPos++
		}
	}

	// Username.
	if userLen > 0 {
		if restPos+userLen > len(rest) {
			return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: truncated username")
		}
		t.Username = string(rest[restPos : restPos+userLen-1]) // exclude NUL
		restPos += userLen
	}

	// Password.
	if pwdLen > 0 {
		if restPos+pwdLen > len(rest) {
			return TlsConnectInfo{}, errors.New("ads: TlsConnectInfo: truncated password")
		}
		t.Password = string(rest[restPos : restPos+pwdLen-1]) // exclude NUL
		restPos += pwdLen
	}

	t.Hostname = hostname
	return t, nil
}

// ParseHex parses a hex string (case-agnostic, ignores ':' and ' ').
// Used for fingerprint comparison (SECURE_ADS_SPEC.md §3).
// Returns the parsed bytes.
func ParseHex(s string) ([]byte, error) {
	// Filter out ':' and ' '.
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

// hexDigit returns the numeric value of a hex digit, or -1 if invalid.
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

// FingerprintMatches compares a SHA-256 fingerprint (hex, case-agnostic,
// ':'/' ' ignored) against a configured fingerprint. Returns true if they
// match byte-exact. The configured fingerprint must be exactly 32 bytes.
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
	// Byte-exact comparison.
	for i := range configured {
		if configured[i] != certSHA256[i] {
			return false, nil
		}
	}
	return true, nil
}
