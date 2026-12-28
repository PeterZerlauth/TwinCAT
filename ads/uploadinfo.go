package ads

import (
	"encoding/binary"
	"errors"
)

// Symbol upload info versions (SymbolUploadInfo.CalcVersion
// in TwinCAT.Ads: the returned byte count picks the version).
const (
	UploadInfoV1 = 1 // 8 bytes: symbols only
	UploadInfoV2 = 2 // 24 bytes: + data types
	UploadInfoV3 = 3 // 64 bytes: + encoding + flags
)

// SymbolUploadInfo.flags bits (TwinCAT.Ads.SymbolUploadFlags).
const (
	UploadFlag64BitPlatform uint32 = 1 << 0
	UploadFlagIncludesBase  uint32 = 1 << 1
	UploadFlagUtf8Names     uint32 = 1 << 2
)

// UploadInfo describes a symbol/data-type upload, the
// 0xF00C/0xF00F response (v1/v2/v3 layouts).
type UploadInfo struct {
	Version           int
	SymbolCount       uint32
	SymbolsBlockSize  uint32
	DataTypeCount     uint32
	DataTypesBlobSize uint32
	// EncodingCodePage is 0 unless the server named a
	// concrete code page (v3).
	EncodingCodePage uint32
	// Flags holds UploadFlag* bits (v3).
	Flags uint32
}

// ParseUploadInfo decodes an 8-, 24- or 64-byte upload info
// payload; the length selects the version (CalcVersion).
func ParseUploadInfo(b []byte) (UploadInfo, error) {
	if len(b) == 8 {
		return UploadInfo{
			Version:          UploadInfoV1,
			SymbolCount:      binary.LittleEndian.Uint32(b),
			SymbolsBlockSize: binary.LittleEndian.Uint32(b[4:]),
		}, nil
	}
	if len(b) < 24 {
		return UploadInfo{}, errors.New("ads: upload info too short")
	}
	info := UploadInfo{
		Version:           UploadInfoV2,
		SymbolCount:       binary.LittleEndian.Uint32(b),
		SymbolsBlockSize:  binary.LittleEndian.Uint32(b[4:]),
		DataTypeCount:     binary.LittleEndian.Uint32(b[8:]),
		DataTypesBlobSize: binary.LittleEndian.Uint32(b[12:]),
	}
	if len(b) >= 64 {
		info.Version = UploadInfoV3
		info.EncodingCodePage = binary.LittleEndian.Uint32(b[32:])
		info.Flags = binary.LittleEndian.Uint32(b[36:])
	}
	return info, nil
}

// EncodeUploadInfoV3 renders the 64-byte v3 upload info
// (0xF00F). Reserved fields stay zero.
func EncodeUploadInfoV3(symbolCount, symbolsBlockSize,
	dataTypeCount, dataTypesBlockSize uint32,
	codePage, flags uint32) []byte {
	b := make([]byte, 64)
	u32 := func(off, v uint32) {
		binary.LittleEndian.PutUint32(b[off:], v)
	}
	u32(0, symbolCount)
	u32(4, symbolsBlockSize)
	u32(8, dataTypeCount)
	u32(12, dataTypesBlockSize)
	u32(32, codePage)
	u32(36, flags)
	return b
}
