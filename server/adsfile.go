package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The file service backs the SYSTEMSERVICE_F* index groups (120-123,
// 131-133) the AdsFile client drives: FOPEN/FCLOSE/FREAD/FWRITE over a
// handle table, FDELETE/FRENAME/FFILEFIND over paths. Files live in a
// host-directory jail (the FileStore root): client paths are resolved
// inside it — lexically and through symlinks (resolve/checkSymlinks) —
// so the service never touches anything outside. The root is unset
// (service disabled) until SetFileRoot names one.
//
// Wire contract (AdsFile.cpp): every group rides CmdReadWrite. FOPEN
// carries the FOpenFlags in IOffset and the path in the write data and
// answers a 4-byte little-endian handle; FREAD/FWRITE/FCLOSE address that
// handle in IOffset; FDELETE carries the path in the write data; FRENAME
// carries "<source>\0<destination>\0"; FFILEFIND answers one 322-byte
// TcFileFindData per call — a GENERIC call (IOffset 1) with a path stats
// the path or (with a "/*" suffix) lists a directory's first child, and
// follow-up calls with the returned cursor handle yield the next entries
// until ErrDeviceNotFound (1804) ends the listing (AdsFile.cpp:40-80).

// maxFindCursors bounds the FFILEFIND cursor table: the client never
// closes cursors, so the oldest is evicted once the cap is reached.
const maxFindCursors = 64

// findCursor is one directory walk: the entries collected by a GENERIC
// "/*" call and how far the cursor has advanced.
type findCursor struct {
	entries []ads.FileFindData
	pos     int
}

// FileStore is the file service backing store. Its mutex guards every
// field — including root — so SetFileRoot and the index-group handlers
// never race; file operations are short, so serializing them is fine
// (TwinCAT's own file service is serialized too). It has its own mutex,
// never s.mu: file operations touch no server state.
type FileStore struct {
	mu       sync.Mutex
	root     string // jail directory; "" disables the file service
	rootReal string // root with symlinks resolved (the containment baseline)

	handles    map[uint32]*os.File // FOPEN handle -> open file
	nextHandle uint32              // next handle to allocate (starts at 1)

	finds     map[uint32]*findCursor // FFILEFIND cursor -> directory walk
	nextFind  uint32                 // next cursor handle (starts at 2; 1 = GENERIC)
	findOrder []uint32               // cursor handles in creation order (eviction)
}

func newFileStore() *FileStore {
	return &FileStore{
		handles:    make(map[uint32]*os.File),
		finds:      make(map[uint32]*findCursor),
		nextHandle: 1,
		nextFind:   2,
	}
}

// requireEnabled fails with ErrServiceNotSupported while no file root is
// configured. The caller holds fs.mu.
func (fs *FileStore) requireEnabled() error {
	if fs.root == "" {
		return symError(ads.ErrServiceNotSupported.Code,
			"file service: no file root configured (SetFileRoot)")
	}
	return nil
}

// resolve maps a client path onto a path inside the file root: Windows
// backslashes become slashes, a leading slash is stripped (TwinCAT paths
// are absolute from the device root; ours from the jail root), and the
// result must not escape the root — lexically (a "../" walk) or through a
// symlink (checkSymlinks). The caller holds fs.mu.
func (fs *FileStore) resolve(path string) (string, error) {
	if strings.ContainsRune(path, 0) {
		return "", symError(ads.ErrDeviceInvalidParam.Code, "file path contains NUL")
	}
	p := strings.ReplaceAll(path, "\\", "/")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", symError(ads.ErrDeviceInvalidParam.Code, "empty file path")
	}
	full := filepath.Join(fs.root, p) // Join cleans; escapes are caught below
	rel, err := filepath.Rel(fs.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", symError(ads.ErrDeviceInvalidParam.Code,
			"file path escapes the file root: "+path)
	}
	if err := fs.checkSymlinks(full); err != nil {
		return "", err
	}
	return full, nil
}

// checkSymlinks verifies that full does not leave the jail through a
// symlink: the deepest existing portion of the path is resolved to its
// real location and must stay inside the real root (SetFileRoot resolves
// the root itself, so a symlinked root path compares correctly). A path
// that cannot be resolved — a dangling symlink, for instance — is
// rejected: a create through it would land at an unverifiable target.
//
// The check runs at request time; a local actor who can rewrite the jail's
// contents could swap a component for a symlink between this check and
// the operation (TOCTOU). Closing that fully needs per-component
// openat(O_NOFOLLOW), which Go does not expose portably (the Windows job
// builds this package too), so the service trusts the jail's contents —
// the operator-chosen directory should not be writable by untrusted
// parties. The caller holds fs.mu.
func (fs *FileStore) checkSymlinks(full string) error {
	prefix := full
	for {
		if _, err := os.Lstat(prefix); err == nil {
			break
		}
		parent := filepath.Dir(prefix)
		if parent == prefix {
			break // cannot happen below an existing root; be safe anyway
		}
		prefix = parent
	}
	real, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"file path cannot be resolved (dangling symlink?): "+full)
	}
	rel, err := filepath.Rel(fs.rootReal, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"file path escapes the file root through a symlink: "+full)
	}
	return nil
}

// newFindCursor registers a directory walk starting at startPos and
// returns its handle. The caller holds fs.mu.
func (fs *FileStore) newFindCursor(entries []ads.FileFindData, startPos int) uint32 {
	for len(fs.findOrder) >= maxFindCursors {
		oldest := fs.findOrder[0]
		fs.findOrder = fs.findOrder[1:]
		delete(fs.finds, oldest)
	}
	// Skip handles still in use: after a uint32 wrap the counter can point
	// at a live cursor, and reusing it would silently rebind that walk.
	h := fs.nextFind
	for {
		if h < 2 {
			h = 2 // never hand out 0 or 1 (GENERIC)
		}
		if fs.finds[h] == nil {
			break
		}
		h++
	}
	fs.nextFind = h + 1
	fs.finds[h] = &findCursor{entries: entries, pos: startPos}
	fs.findOrder = append(fs.findOrder, h)
	return h
}

// fileService dispatches the SYSTEMSERVICE_F* index groups — the
// readWrite switch routes all seven here (adsfile.go's wire contract).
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

// fileOpen serves FOPEN (120): IOffset carries the FOpenFlags, the write
// data the path; the response is the 4-byte little-endian handle. Write-
// mode opens create and truncate (APPEND appends); ENSURE_DIR creates the
// parent directory; a missing file in read mode is ErrDeviceNotFound —
// the code adstool surfaces after a delete (AdsTool help, "file read").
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
		if flags&ads.FOpenEnsureDir != 0 {
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return nil, fileErr(err, "file open")
			}
		}
	}
	f, err := os.OpenFile(full, oFlags, 0o644)
	if err != nil {
		return nil, fileErr(err, "file open")
	}
	// Skip handles still in use: after a uint32 wrap the counter can point
	// at a live file, and reusing it would silently rebind that client's
	// open file (and leak the old descriptor).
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

// fileClose serves FCLOSE (121): IOffset is the FOPEN handle. An unknown
// handle is ErrDeviceNotFound.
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

// maxFileRead caps one FREAD's buffer: ReadSize is client-controlled and
// the vendored client reads in 1 MiB chunks (AdsTool RunFile), so a huge
// request is clamped rather than allocated.
const maxFileRead = 1 << 24 // 16 MiB

// fileRead serves FREAD (122): IOffset is the handle, ReadSize the maximum
// bytes; the response carries however many bytes were available. EOF is
// success with zero bytes — the AdsFile::Read loop (and adstool file
// read) runs until bytesRead hits 0, so an error at EOF would break it.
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
	// A short read is a normal EOF (ErrUnexpectedEOF); nothing read at
	// all is io.EOF. Both end the client's read loop cleanly.
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, fileErr(err, "file read")
	}
	return buf[:n], nil
}

// fileWrite serves FWRITE (123): IOffset is the handle, the write data the
// bytes to append to the file's current position.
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

// fileDelete serves FDELETE (131): the write data is the path (no NUL). A
// missing path is ErrDeviceNotFound; a non-empty directory surfaces as
// ErrDeviceError (os.Remove's ENOTEMPTY).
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

// fileRename serves FRENAME (132): the write data is
// "<source>\0<destination>\0" (AdsFile.cpp:154-173). Without the OVERWRITE
// flag an existing destination is ErrDeviceExists — the check adstool
// --overwrite documents (AdsTool help, "file rename").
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
	// The source must exist (ErrDeviceNotFound — the 1804 adstool
	// surfaces for a missing path) before the destination gate is
	// consulted, so "source missing, destination exists" reports the
	// source problem, not ErrDeviceExists.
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

// splitNulPair parses "<source>\0<destination>\0" (the FRENAME write
// data); both paths must be non-empty and nothing may follow the second
// NUL.
func splitNulPair(data []byte) (string, string, error) {
	parts := bytes.Split(data, []byte{0})
	if len(parts) != 3 || len(parts[0]) == 0 || len(parts[1]) == 0 || len(parts[2]) != 0 {
		return "", "", symError(ads.ErrDeviceInvalidParam.Code,
			"file rename: write data is not <source>\\0<destination>\\0")
	}
	return string(parts[0]), string(parts[1]), nil
}

// fileFind serves FFILEFIND (133), one TcFileFindData per call:
//
//   - IOffset 1 (GENERIC) with a path stats that path — the response's
//     HFile is 0, the cursor is unused for a stat; a path ending in "/*"
//     instead lists the directory's children ("/*" alone lists the file
//     root), allocating a cursor whose handle comes back in HFile. An
//     empty directory answers ErrDeviceNotFound, which the client reads
//     as "no entries" (AdsFile.cpp:51).
//   - IOffset > 1 is a cursor: the next entry, or ErrDeviceNotFound at
//     the end of the listing (the client's stop condition).
//
// A missing path is ErrDeviceNotFound — the 1804 adstool file find
// surfaces for a non-existent base path (AdsTool help).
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

// findStat stats one path (the GENERIC find without a "/*" suffix). "/"
// or "" stat the file root itself. The caller holds fs.mu.
func (fs *FileStore) findStat(path string) ([]byte, error) {
	var full string
	if path == "/" || path == "" {
		full = fs.root
	} else {
		var err error
		full, err = fs.resolve(path)
		if err != nil {
			return nil, err
		}
	}
	st, err := os.Lstat(full)
	if err != nil {
		return nil, symError(ads.ErrDeviceNotFound.Code, "file find: no such path: "+path)
	}
	return fileFindDataImage(0, ads.FileFindData{
		FileAttributes: fileAttrs(st.IsDir()),
		Name:           filepath.Base(full),
	}), nil
}

// findChildren lists a directory's children (the GENERIC find with a
// "/*" suffix; dir "" or "/" lists the file root). The first entry goes
// out with a fresh cursor handle in HFile; the rest follow on cursor
// calls. The caller holds fs.mu.
func (fs *FileStore) findChildren(dir string) ([]byte, error) {
	var full string
	if dir == "" || dir == "/" {
		full = fs.root
	} else {
		var err error
		full, err = fs.resolve(dir)
		if err != nil {
			return nil, err
		}
	}
	st, err := os.Stat(full)
	if err != nil || !st.IsDir() {
		return nil, symError(ads.ErrDeviceNotFound.Code, "file find: not a directory: "+dir)
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, fileErr(err, "file find")
	}
	var kids []ads.FileFindData
	for _, e := range entries {
		// readdir order is fine: the client pushes directories and
		// prints files as the entries come (AdsFile.cpp:126-137).
		kids = append(kids, ads.FileFindData{
			FileAttributes: fileAttrs(e.IsDir()),
			Name:           e.Name(),
		})
	}
	if len(kids) == 0 {
		return nil, symError(ads.ErrDeviceNotFound.Code, "file find: empty directory")
	}
	// The first child goes out with this response; the cursor resumes at
	// the second one (pos 0 would repeat the first child).
	h := fs.newFindCursor(kids, 1)
	return fileFindDataImage(h, kids[0]), nil
}

// fileAttrs maps "is a directory" onto the attribute bit the client
// checks (AdsFile.cpp:29).
func fileAttrs(isDir bool) uint32 {
	if isDir {
		return ads.FileAttributeDirectory
	}
	return 0
}

// fileFindDataImage builds one 322-byte TcFileFindData: HFile and the
// attribute word little endian, the name NUL-padded into cFileName[260]
// (overlong names are truncated — the client NUL-terminates the last byte
// itself, AdsFile.cpp:63-65), reserved and unused fields zero.
func fileFindDataImage(hFile uint32, d ads.FileFindData) []byte {
	b := make([]byte, ads.FileFindDataSize)
	binary.LittleEndian.PutUint32(b[0:4], hFile)
	binary.LittleEndian.PutUint32(b[4:8], d.FileAttributes)
	copy(b[48:48+260], d.Name)
	return b
}

// fileErr maps an OS error onto the file service's ADS codes: missing
// paths are ErrDeviceNotFound (1804 — the code the AdsFile client and
// adstool treat as "not there"), permission problems ErrAccessDenied,
// everything else ErrDeviceError.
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
