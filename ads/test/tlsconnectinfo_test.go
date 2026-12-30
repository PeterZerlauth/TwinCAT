package ads_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

func TestTlsConnectInfoEncodeDecodeRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		info ads.TlsConnectInfo
	}{
		{
			name: "minimal no credentials",
			info: ads.TlsConnectInfo{
				Flags:    0,
				Error:    0,
				NetId:    [6]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
				Username: "",
				Password: "",
				Hostname: "test-host",
			},
		},
		{
			name: "with credentials",
			info: ads.TlsConnectInfo{
				Flags:    ads.FlagResponse | ads.FlagAmsAllowed,
				Error:    ads.TlsErrNone,
				NetId:    [6]byte{0x0A, 0x00, 0x01, 0x01, 0x00, 0x00},
				Username: "admin",
				Password: "secret",
				Hostname: "router1.example.com",
			},
		},
		{
			name: "long hostname >32 bytes",
			info: ads.TlsConnectInfo{
				Flags:    ads.FlagSelfSigned | ads.FlagIPAddress | ads.FlagIgnoreCn,
				Error:    ads.TlsErrNone,
				NetId:    [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF},
				Username: "user",
				Password: "pass",
				Hostname: "this-is-a-very-long-hostname-that-exceeds-32-bytes.example.com",
			},
		},
		{
			name: "all flags set",
			info: ads.TlsConnectInfo{
				Flags:    ads.FlagResponse | ads.FlagAmsAllowed | ads.FlagServerInfo | ads.FlagOwnFile | ads.FlagSelfSigned | ads.FlagIPAddress | ads.FlagIgnoreCn | ads.FlagAddRemote | ads.FlagForcePwdChk,
				Error:    ads.TlsErrUnsupportedVer,
				NetId:    [6]byte{},
				Username: "x",
				Password: "y",
				Hostname: "h",
			},
		},
		{
			name: "empty hostname",
			info: ads.TlsConnectInfo{
				Flags:    ads.FlagResponse,
				Error:    ads.TlsErrBadUserOrPwd,
				NetId:    [6]byte{1, 2, 3, 4, 5, 6},
				Username: "",
				Password: "",
				Hostname: "",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encoded := tt.info.Encode()
			if len(encoded) < 64 {
				t.Fatalf("encoded length %d < 64", len(encoded))
			}

			decoded, err := ads.DecodeTlsConnectInfo(encoded)
			if err != nil {
				t.Fatalf("DecodeTlsConnectInfo: %v", err)
			}

			if decoded.Flags != tt.info.Flags {
				t.Errorf("Flags = %#x, want %#x", decoded.Flags, tt.info.Flags)
			}
			if decoded.Error != tt.info.Error {
				t.Errorf("ads.Error = %d, want %d", decoded.Error, tt.info.Error)
			}
			if decoded.NetId != tt.info.NetId {
				t.Errorf("ads.NetId = %v, want %v", decoded.NetId, tt.info.NetId)
			}
			if decoded.Username != tt.info.Username {
				t.Errorf("Username = %q, want %q", decoded.Username, tt.info.Username)
			}
			if decoded.Password != tt.info.Password {
				t.Errorf("Password = %q, want %q", decoded.Password, tt.info.Password)
			}
			if decoded.Hostname != tt.info.Hostname {
				t.Errorf("Hostname = %q, want %q", decoded.Hostname, tt.info.Hostname)
			}
		})
	}
}

func TestTlsConnectInfoEncodeLength(t *testing.T) {
	info := ads.TlsConnectInfo{
		Flags:    0,
		NetId:    [6]byte{},
		Username: "",
		Password: "",
		Hostname: "short",
	}
	encoded := info.Encode()
	if len(encoded) != 64 {
		t.Errorf("encoded length = %d, want 64 (no overflow)", len(encoded))
	}
}

func TestTlsConnectInfoDecodeResponseValidation(t *testing.T) {
	// Valid response: FLAG_RESPONSE + FLAG_AMS_ALLOWED
	resp := ads.TlsConnectInfo{
		Flags: ads.FlagResponse | ads.FlagAmsAllowed,
		Error: ads.TlsErrNone,
		NetId: [6]byte{1, 2, 3, 4, 5, 6},
	}
	encoded := resp.Encode()
	decoded, err := ads.DecodeTlsConnectInfo(encoded)
	if err != nil {
		t.Fatalf("decode valid response: %v", err)
	}
	if decoded.Flags&ads.FlagResponse == 0 {
		t.Error("missing FLAG_RESPONSE")
	}
	if decoded.Flags&ads.FlagAmsAllowed == 0 {
		t.Error("missing FLAG_AMS_ALLOWED")
	}

	// Missing FLAG_RESPONSE
	resp.Flags = ads.FlagAmsAllowed
	encoded = resp.Encode()
	decoded, err = ads.DecodeTlsConnectInfo(encoded)
	if err != nil {
		t.Fatalf("decode response without FLAG_RESPONSE: %v", err)
	}
	if decoded.Flags&ads.FlagResponse != 0 {
		t.Error("FLAG_RESPONSE should not be set")
	}
}

func TestTlsConnectInfoDecodeErrorCodes(t *testing.T) {
	tests := []struct {
		name string
		err  uint8
	}{
		{"no error", ads.TlsErrNone},
		{"unsupported version", ads.TlsErrUnsupportedVer},
		{"cert mismatch", ads.TlsErrCertMismatch},
		{"unknown cert", ads.TlsErrUnknownCert},
		{"bad user or pwd", ads.TlsErrBadUserOrPwd},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := ads.TlsConnectInfo{
				Flags: ads.FlagResponse | ads.FlagAmsAllowed,
				Error: tt.err,
				NetId: [6]byte{},
			}
			encoded := info.Encode()
			decoded, err := ads.DecodeTlsConnectInfo(encoded)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if decoded.Error != tt.err {
				t.Errorf("ads.Error = %d, want %d", decoded.Error, tt.err)
			}
		})
	}
}

func TestTlsConnectInfoDecodeExtraBytesDiscarded(t *testing.T) {
	info := ads.TlsConnectInfo{
		Flags:    ads.FlagResponse | ads.FlagAmsAllowed,
		Error:    ads.TlsErrNone,
		NetId:    [6]byte{1, 2, 3, 4, 5, 6},
		Username: "test",
		Password: "pass",
		Hostname: "host",
	}
	encoded := info.Encode()

	// Append extra bytes after the encoded info.
	encoded = append(encoded, []byte("extra garbage")...)

	decoded, err := ads.DecodeTlsConnectInfo(encoded)
	if err != nil {
		t.Fatalf("decode with extra bytes: %v", err)
	}
	if decoded.Hostname != "host" {
		t.Errorf("Hostname = %q, want %q", decoded.Hostname, "host")
	}
	if decoded.Username != "test" {
		t.Errorf("Username = %q, want %q", decoded.Username, "test")
	}
}

func TestParseHex(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []byte
		wantErr bool
	}{
		{"lowercase", "0123456789abcdef", []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, false},
		{"uppercase", "0123456789ABCDEF", []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, false},
		{"mixed case", "0123456789AbCdEf", []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, false},
		{"with colons", "01:23:45:67:89:ab:cd:ef", []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, false},
		{"with spaces", "01 23 45 67 89 ab cd ef", []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, false},
		{"with colons and spaces", "01:23 45:67 89:ab cd:ef", []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, false},
		{"empty", "", []byte{}, false},
		{"odd nibbles", "012", nil, true},
		{"invalid char", "012g", nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ads.ParseHex(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ads.ParseHex(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if !tt.wantErr && !bytes.Equal(got, tt.want) {
				t.Errorf("ads.ParseHex(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestFingerprintMatches(t *testing.T) {
	// SHA-256 of the empty string.
	emptyHash := []byte{
		0xe3, 0xb0, 0xc4, 0x42, 0x98, 0xfc, 0x1c, 0x14,
		0x9a, 0xfb, 0xf4, 0xc8, 0x99, 0x6f, 0xb9, 0x24,
		0x27, 0xae, 0x41, 0xe4, 0x64, 0x9b, 0x93, 0x4c,
		0xa4, 0x95, 0x99, 0x1b, 0x78, 0x52, 0xb8, 0x55,
	}

	tests := []struct {
		name           string
		hexFingerprint string
		want           bool
	}{
		{"exact match lowercase", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", true},
		{"exact match uppercase", "E3B0C44298FC1C149AFBF4C8996FB92427AE41E4649B934CA495991B7852B855", true},
		{"exact match with colons", "e3:b0:c4:42:98:fc:1c:14:9a:fb:f4:c8:99:6f:b9:24:27:ae:41:e4:64:9b:93:4c:a4:95:99:1b:78:52:b8:55", true},
		{"mismatch", "0000000000000000000000000000000000000000000000000000000000000000", false},
		{"too short", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b85", false},
		{"too long", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b85500", false},
		{"invalid hex", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ads.FingerprintMatches(emptyHash, tt.hexFingerprint)
			// Bad hex or length errors; mismatch returns false.
			if tt.name == "invalid hex" || tt.name == "too short" || tt.name == "too long" {
				if err == nil {
					t.Errorf("ads.FingerprintMatches(%q) expected error, got nil", tt.hexFingerprint)
				}
				return
			}
			if err != nil {
				t.Errorf("ads.FingerprintMatches(%q) unexpected error: %v", tt.hexFingerprint, err)
				return
			}
			if got != tt.want {
				t.Errorf("ads.FingerprintMatches(emptyHash, %q) = %v, want %v", tt.hexFingerprint, got, tt.want)
			}
		})
	}
}

func TestTlsConnectInfoHostnameTruncation(t *testing.T) {
	// Long hostnames truncate to ads.HostnameMax-1.
	longHost := string(make([]byte, 2000))
	for i := range longHost {
		longHost = longHost[:i] + string(rune('a'+i%26)) + longHost[i+1:]
	}

	info := ads.TlsConnectInfo{
		Flags:    ads.FlagResponse,
		NetId:    [6]byte{},
		Hostname: longHost,
	}

	// Encode should truncate to ads.HostnameMax-1 = 1023
	encoded := info.Encode()

	// Decode should give us back the truncated hostname
	decoded, err := ads.DecodeTlsConnectInfo(encoded)
	if err != nil {
		t.Fatalf("decode truncated hostname: %v", err)
	}

	if len(decoded.Hostname) != ads.HostnameMax-1 {
		t.Errorf("decoded hostname length = %d, want %d", len(decoded.Hostname), ads.HostnameMax-1)
	}
}

func TestTlsConnectInfoCredentialLengthLimit(t *testing.T) {
	// Credentials >254 bytes should be truncated
	longUser := string(make([]byte, 300))
	for i := range longUser {
		longUser = longUser[:i] + string(rune('u')) + longUser[i+1:]
	}
	longPass := string(make([]byte, 300))
	for i := range longPass {
		longPass = longPass[:i] + string(rune('p')) + longPass[i+1:]
	}

	info := ads.TlsConnectInfo{
		Flags:    ads.FlagResponse | ads.FlagAddRemote | ads.FlagIPAddress | ads.FlagIgnoreCn | ads.FlagForcePwdChk,
		NetId:    [6]byte{},
		Username: longUser,
		Password: longPass,
		Hostname: "h",
	}

	encoded := info.Encode()
	decoded, err := ads.DecodeTlsConnectInfo(encoded)
	if err != nil {
		t.Fatalf("decode long credentials: %v", err)
	}

	if len(decoded.Username) != 254 {
		t.Errorf("Username length = %d, want 254", len(decoded.Username))
	}
	if len(decoded.Password) != 254 {
		t.Errorf("Password length = %d, want 254", len(decoded.Password))
	}
}
