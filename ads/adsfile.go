package ads

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// FOpenFlags are the SYSTEMSERVICE_FOPEN flag bits (AdsFile.h:14-27),
// carried in the IOffset of the FOPEN / FDELETE / FRENAME / FFILEFIND
// READ_WRITE requests. BINARY and TEXT only matter on Windows targets;
// SHIFT_OPENPATH is a shift amount, not a flag (it collides with BINARY:
// FRENAME carries SYSTEMSERVICE_OPENGENERIC shifted into the high half of
// the flags word, AdsTool/main.cpp:502).
type FOpenFlags uint32

const (
	FOpenRead            FOpenFlags = 1 << 0
	FOpenWrite           FOpenFlags = 1 << 1
	FOpenAppend          FOpenFlags = 1 << 2
	FOpenPlus            FOpenFlags = 1 << 3
	FOpenBinary          FOpenFlags = 1 << 4
	FOpenText            FOpenFlags = 1 << 5
	FOpenEnsureDir       FOpenFlags = 1 << 6
	FOpenEnableDir       FOpenFlags = 1 << 7
	FOpenOverwrite       FOpenFlags = 1 << 8
	FOpenOverwriteRename FOpenFlags = 1 << 9
	FOpenShiftOpenPath              = 16
)

// File attribute bits of TcFileFindData.dwFileAttributes (the subset the
// AdsFile client interprets: AdsFile.cpp:29 checks the directory bit).
const FileAttributeDirectory uint32 = 0x10

// FileFindDataSize is the wire size of TcFileFindData (AdsFile.cpp:20-37):
// hFile u32, dwFileAttributes u32, 5 x u64 reserved, cFileName[260],
// 14 unused bytes — 322 bytes, packed little endian.
const FileFindDataSize = 322

// FileFindData is one parsed TcFileFindData entry. Name is the NUL-padded
// cFileName with its padding stripped; the reserved and unused fields are
// not exposed (the client never reads them).
type FileFindData struct {
	HFile          uint32 // find cursor for the next entry (0 for a plain stat)
	FileAttributes uint32
	Name           string
}

// IsDirectory reports the FILE_ATTRIBUTE_DIRECTORY bit.
func (d FileFindData) IsDirectory() bool {
	return d.FileAttributes&FileAttributeDirectory != 0
}

// ParseFileFindData parses one 322-byte TcFileFindData image (little
// endian, packed). Shorter input is a protocol violation.
func ParseFileFindData(b []byte) (FileFindData, error) {
	if len(b) < FileFindDataSize {
		return FileFindData{}, fmt.Errorf("ads: file find data too short: %d < %d",
			len(b), FileFindDataSize)
	}
	// The device fills cFileName up to its last byte and hands it out
	// NUL-terminated (AdsFile.cpp:63-65), so strip the NUL padding.
	name := string(bytes.TrimRight(b[48:48+260], "\x00"))
	return FileFindData{
		HFile:          binary.LittleEndian.Uint32(b[0:4]),
		FileAttributes: binary.LittleEndian.Uint32(b[4:8]),
		Name:           name,
	}, nil
}
