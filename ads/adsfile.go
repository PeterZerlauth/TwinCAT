package ads

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// FOpenFlags are the SYSTEMSERVICE_FOPEN flag bits.
// They ride in the IOffset of file-service requests.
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

// FileAttributeDirectory is the directory bit of
// TcFileFindData.dwFileAttributes.
const FileAttributeDirectory uint32 = 0x10

// FileFindDataSize is the wire size of TcFileFindData.
// 322 bytes, packed little-endian.
const FileFindDataSize = 322

// FileFindData is one parsed TcFileFindData entry.
type FileFindData struct {
	HFile          uint32 // find cursor for the next entry (0 for a plain stat)
	FileAttributes uint32
	Name           string
}

// IsDirectory reports the FILE_ATTRIBUTE_DIRECTORY bit.
func (d FileFindData) IsDirectory() bool {
	return d.FileAttributes&FileAttributeDirectory != 0
}

// ParseFileFindData parses one 322-byte TcFileFindData
// image; short input is a protocol violation.
func ParseFileFindData(b []byte) (FileFindData, error) {
	if len(b) < FileFindDataSize {
		return FileFindData{}, fmt.Errorf("ads: file find data too short: %d < %d",
			len(b), FileFindDataSize)
	}
	// cFileName arrives NUL-padded; strip the padding.
	name := string(bytes.TrimRight(b[48:48+260], "\x00"))
	return FileFindData{
		HFile:          binary.LittleEndian.Uint32(b[0:4]),
		FileAttributes: binary.LittleEndian.Uint32(b[4:8]),
		Name:           name,
	}, nil
}

// EncodeFileFindData builds one 322-byte image.
// Pairs with ParseFileFindData; name is NUL-padded.
func EncodeFileFindData(d FileFindData) []byte {
	b := make([]byte, FileFindDataSize)
	binary.LittleEndian.PutUint32(b[0:4], d.HFile)
	binary.LittleEndian.PutUint32(b[4:8], d.FileAttributes)
	copy(b[48:48+260], d.Name)
	return b
}

// EncodeNulPair joins two strings as "<a>\0<b>\0",
// the FRENAME write-data format.
func EncodeNulPair(a, b string) []byte {
	buf := make([]byte, 0, len(a)+len(b)+2)
	buf = append(buf, a...)
	buf = append(buf, 0)
	buf = append(buf, b...)
	buf = append(buf, 0)
	return buf
}

// SplitNulPair splits "<a>\0<b>\0"; both parts must
// be non-empty and nothing may follow.
func SplitNulPair(data []byte) (string, string, error) {
	parts := bytes.Split(data, []byte{0})
	if len(parts) != 3 || len(parts[0]) == 0 || len(parts[1]) == 0 || len(parts[2]) != 0 {
		return "", "", errors.New("ads: not <source>\\0<destination>\\0")
	}
	return string(parts[0]), string(parts[1]), nil
}
