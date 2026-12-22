package main

import (
	"math"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

func TestParseValue(t *testing.T) {
	tests := []struct {
		dt   uint32
		in   string
		want any
	}{
		{ads.DTBool, "true", true},
		{ads.DTBool, "0", false},
		{ads.DTSInt, "-7", int8(-7)},
		{ads.DTInt, "300", int16(300)},
		{ads.DTDInt, "42", int32(42)},
		{ads.DTLInt, "-9223372036854775808", int64(math.MinInt64)},
		{ads.DTByte, "255", uint8(255)},
		{ads.DTWord, "65535", uint16(65535)},
		{ads.DTDWord, "4294967295", uint32(4294967295)},
		{ads.DTLWord, "18446744073709551615", uint64(math.MaxUint64)},
		{ads.DTReal, "3.5", float32(3.5)},
		{ads.DTLReal, "2.718281828459045", float64(2.718281828459045)},
	}
	for _, tt := range tests {
		got, err := parseValue(tt.dt, tt.in)
		if err != nil {
			t.Errorf("parseValue(%#x, %q): %v", tt.dt, tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("parseValue(%#x, %q) = %#v, want %#v", tt.dt, tt.in, got, tt.want)
		}
	}
}

func TestParseValueErrors(t *testing.T) {
	tests := []struct {
		desc string
		dt   uint32
		in   string
	}{
		{"DINT overflow", ads.DTDInt, "3000000000"},
		{"BYTE negative", ads.DTByte, "-1"},
		{"BOOL bad value", ads.DTBool, "yes"},
		{"REAL bad value", ads.DTReal, "abc"},
		{"STRING unsupported", ads.DTString, "abc"},
		{"BIGTYPE unsupported", ads.DTBigType, "1"},
	}
	for _, tt := range tests {
		if _, err := parseValue(tt.dt, tt.in); err == nil {
			t.Errorf("%s: parseValue(%#x, %q): want error", tt.desc, tt.dt, tt.in)
		}
	}
}

func TestFormatValue(t *testing.T) {
	tests := []struct {
		in   any
		want string
	}{
		{true, "true"},
		{false, "false"},
		{int8(-7), "-7"},
		{int16(300), "300"},
		{int32(42), "42"},
		{int64(math.MinInt64), "-9223372036854775808"},
		{uint8(255), "255"},
		{uint16(65535), "65535"},
		{uint32(4294967295), "4294967295"},
		{uint64(math.MaxUint64), "18446744073709551615"},
		{float32(3.5), "3.5"},
		{float64(2.5), "2.5"},
	}
	for _, tt := range tests {
		if got := formatValue(tt.in); got != tt.want {
			t.Errorf("formatValue(%#v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDataTypeName(t *testing.T) {
	tests := []struct {
		dt   uint32
		want string
	}{
		{ads.DTVoid, "VOID"},
		{ads.DTInt, "INT"},
		{ads.DTDInt, "DINT"},
		{ads.DTReal, "REAL"},
		{ads.DTLReal, "LREAL"},
		{ads.DTSInt, "SINT"},
		{ads.DTByte, "BYTE"},
		{ads.DTWord, "WORD"},
		{ads.DTDWord, "DWORD"},
		{ads.DTLInt, "LINT"},
		{ads.DTLWord, "LWORD"},
		{ads.DTString, "STRING"},
		{ads.DTWString, "WSTRING"},
		{ads.DTBool, "BOOL"},
		{ads.DTBigType, "BIGTYPE"},
		{0x77, "0x77"}, // unknown codes fall back to hex
	}
	for _, tt := range tests {
		if got := dataTypeName(tt.dt); got != tt.want {
			t.Errorf("dataTypeName(%#x) = %q, want %q", tt.dt, got, tt.want)
		}
	}
}
