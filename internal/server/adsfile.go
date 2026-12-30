package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// The file service backs the SYSTEMSERVICE_F* groups.
// Jailed to a host dir; SetFileRoot enables it.

// fileService dispatches the SYSTEMSERVICE_F* groups.
func (s *Server) fileService(req ads.ReadWriteRequest) ([]byte, error) {
	switch req.IGroup {
	case ads.IGrpSysServFOpen:
		return s.fileOpen(req)
	case ads.IGrpSysServFClose:
		return s.fileClose(req)
	case ads.IGrpSysServFRead:
		return s.fileRead(req)
	case ads.IGrpSysServFWrite:
		return s.fileWrite(req)
	case ads.IGrpSysServFDelete:
		return s.fileDelete(req)
	case ads.IGrpSysServFRename:
		return s.fileRename(req)
	case ads.IGrpSysServFFind:
		return s.fileFind(req)
	default:
		return nil, symError(ads.ErrInvalidGroup.Code,
			fmt.Sprintf("file service: index group %d", req.IGroup))
	}
}

// fileOpen serves FOPEN (120).
// The response is a 4-byte little-endian handle.
func (s *Server) fileOpen(req ads.ReadWriteRequest) ([]byte, error) {
	fs := s.files
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.requireEnabled(); err != nil {
		return nil, err
	}
	if len(req.WriteData) == 0 {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "file open: empty path")
	}
	flags := ads.FOpenFlags(req.IOffset)
	full, err := fs.resolve(string(req.WriteData))
	if err != nil {
		return nil, err
	}

	if st, err := os.Stat(full); err == nil && st.IsDir() && flags&ads.FOpenEnableDir == 0 {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"file open: directory needs ENABLE_DIR: "+string(req.WriteData))
	}

	writable := flags&(ads.FOpenWrite|ads.FOpenPlus) != 0
	oFlags := os.O_RDONLY
	if writable {
		oFlags = os.O_RDWR | os.O_CREATE
		if flags&ads.FOpenAppend != 0 {
			oFlags |= os.O_APPEND
		} else {
			oFlags |= os.O_TRUNC
		}
	}
	if writable && flags&ads.FOpenEnsureDir != 0 {
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, fileErr(err, "file open")
		}
	}
	f, err := os.OpenFile(full, oFlags, 0o644)
	if err != nil {
		return nil, fileErr(err, "file open")
	}
	// Skip live handles: a uint32 wrap can land on one.
	h := fs.nextHandle
	for {
		if h == 0 {
			h = 1 // the wrap landed on the reserved zero handle
		}
		if fs.handles[h] == nil {
			break
		}
		h++
	}
	fs.nextHandle = h + 1
	fs.handles[h] = f

	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, h)
	return b, nil
}

// fileClose serves FCLOSE (121).
// An unknown handle is ErrDeviceNotFound.
func (s *Server) fileClose(req ads.ReadWriteRequest) ([]byte, error) {
	fs := s.files
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.requireEnabled(); err != nil {
		return nil, err
	}
	f, ok := fs.handles[req.IOffset]
	if !ok {
		return nil, symError(ads.ErrDeviceNotFound.Code,
			fmt.Sprintf("file close: unknown handle %d", req.IOffset))
	}
	delete(fs.handles, req.IOffset)
	if err := f.Close(); err != nil {
		return nil, fileErr(err, "file close")
	}
	return nil, nil
}

// maxFileRead caps one FREAD's buffer size.
// ReadSize is client-controlled, so it is clamped.
const maxFileRead = 1 << 24 // 16 MiB

// fileRead serves FREAD (122).
// EOF is success with zero bytes, not an error.
func (s *Server) fileRead(req ads.ReadWriteRequest) ([]byte, error) {
	fs := s.files
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.requireEnabled(); err != nil {
		return nil, err
	}
	f, ok := fs.handles[req.IOffset]
	if !ok {
		return nil, symError(ads.ErrDeviceNotFound.Code,
			fmt.Sprintf("file read: unknown handle %d", req.IOffset))
	}
	if req.ReadSize == 0 {
		return nil, nil
	}
	size := req.ReadSize
	if size > maxFileRead {
		size = maxFileRead
	}
	buf := make([]byte, size)
	n, err := io.ReadFull(f, buf)
	// Short reads and io.EOF are both normal
	// ends to the client's read loop.
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, fileErr(err, "file read")
	}
	return buf[:n], nil
}

// fileWrite serves FWRITE (123).
// The write data appends at the current position.
func (s *Server) fileWrite(req ads.ReadWriteRequest) ([]byte, error) {
	fs := s.files
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.requireEnabled(); err != nil {
		return nil, err
	}
	f, ok := fs.handles[req.IOffset]
	if !ok {
		return nil, symError(ads.ErrDeviceNotFound.Code,
			fmt.Sprintf("file write: unknown handle %d", req.IOffset))
	}
	if _, err := f.Write(req.WriteData); err != nil {
		return nil, fileErr(err, "file write")
	}
	return nil, nil
}

// fileDelete serves FDELETE (131).
// The write data is the path, without a NUL.
func (s *Server) fileDelete(req ads.ReadWriteRequest) ([]byte, error) {
	fs := s.files
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.requireEnabled(); err != nil {
		return nil, err
	}
	if len(req.WriteData) == 0 {
		return nil, symError(ads.ErrDeviceInvalidParam.Code, "file delete: empty path")
	}
	full, err := fs.resolve(string(req.WriteData))
	if err != nil {
		return nil, err
	}
	if err := os.Remove(full); err != nil {
		return nil, fileErr(err, "file delete")
	}
	return nil, nil
}

// fileRename serves FRENAME (132).
// Write data is "<source>\0<destination>\0".
func (s *Server) fileRename(req ads.ReadWriteRequest) ([]byte, error) {
	fs := s.files
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.requireEnabled(); err != nil {
		return nil, err
	}
	src, dst, err := splitNulPair(req.WriteData)
	if err != nil {
		return nil, err
	}
	srcFull, err := fs.resolve(src)
	if err != nil {
		return nil, err
	}
	dstFull, err := fs.resolve(dst)
	if err != nil {
		return nil, err
	}
	// Check the source before the destination
	// gate so a missing source wins.
	if _, err := os.Lstat(srcFull); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, symError(ads.ErrDeviceNotFound.Code, "file rename: no such source: "+src)
		}
		return nil, fileErr(err, "file rename")
	}
	flags := ads.FOpenFlags(req.IOffset)
	if flags&ads.FOpenOverwrite == 0 {
		if _, err := os.Lstat(dstFull); err == nil {
			return nil, symError(ads.ErrDeviceExists.Code,
				"file rename: destination exists (set OVERWRITE to replace)")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fileErr(err, "file rename")
		}
	}
	if err := os.Rename(srcFull, dstFull); err != nil {
		return nil, fileErr(err, "file rename")
	}
	return nil, nil
}

// splitNulPair parses "<source>\0<destination>\0"
// via the shared ads codec.
func splitNulPair(data []byte) (string, string, error) {
	src, dst, err := ads.SplitNulPair(data)
	if err != nil {
		return "", "", symError(ads.ErrDeviceInvalidParam.Code,
			"file rename: write data is not <source>\\0<destination>\\0")
	}
	return src, dst, nil
}

// fileFind serves FFILEFIND (133).
// IOffset 1 is a stat/list; >1 is a cursor.
func (s *Server) fileFind(req ads.ReadWriteRequest) ([]byte, error) {
	fs := s.files
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.requireEnabled(); err != nil {
		return nil, err
	}

	if req.IOffset == 1 { // GENERIC: the first call of a find
		if len(req.WriteData) == 0 {
			return nil, symError(ads.ErrDeviceInvalidParam.Code, "file find: missing path")
		}
		path := strings.ReplaceAll(string(req.WriteData), "\\", "/")
		if strings.HasSuffix(path, "/*") {
			return fs.findChildren(strings.TrimSuffix(path, "/*"))
		}
		return fs.findStat(path)
	}
	if req.IOffset > 1 { // cursor: the next entry
		cur, ok := fs.finds[req.IOffset]
		if !ok {
			return nil, symError(ads.ErrDeviceNotFound.Code,
				fmt.Sprintf("file find: unknown cursor %d", req.IOffset))
		}
		if cur.pos >= len(cur.entries) {
			delete(fs.finds, req.IOffset) // exhausted; drop it
			return nil, symError(ads.ErrDeviceNotFound.Code, "file find: end of directory")
		}
		entry := cur.entries[cur.pos]
		cur.pos++
		if cur.pos >= len(cur.entries) {
			delete(fs.finds, req.IOffset)
		}
		return fileFindDataImage(req.IOffset, entry), nil
	}
	return nil, symError(ads.ErrDeviceInvalidParam.Code, "file find: offset 0")
}

// fileErr maps OS errors onto ADS file codes.
// Missing paths and denials get distinct codes.
func fileErr(err error, op string) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return symError(ads.ErrDeviceNotFound.Code, op)
	case errors.Is(err, os.ErrPermission):
		return symError(ads.ErrAccessDenied.Code, op)
	default:
		return symError(ads.ErrDeviceError.Code, op+": "+err.Error())
	}
}
