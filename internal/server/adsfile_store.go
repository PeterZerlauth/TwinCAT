package server

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// maxFindCursors bounds the FFILEFIND cursor table.
// The oldest cursor is evicted at the cap.
const maxFindCursors = 64

// findCursor is one directory walk: entries
// collected and how far the cursor advanced.
type findCursor struct {
	entries []ads.FileFindData
	pos     int
}

// FileStore is the file service backing store.
// Its own mutex guards all fields; never s.mu.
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

// requireEnabled fails until a file root is set.
// The caller holds fs.mu.
func (fs *FileStore) requireEnabled() error {
	if fs.root == "" {
		return symError(ads.ErrServiceNotSupported.Code,
			"file service: no file root configured (SetFileRoot)")
	}
	return nil
}

// resolve maps a client path onto a jailed path.
// Caller holds fs.mu; escapes are rejected.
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

// checkSymlinks verifies a path stays in jail.
// Symlinks are resolved; caller holds fs.mu.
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
	realPath, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"file path cannot be resolved (dangling symlink?): "+full)
	}
	rel, err := filepath.Rel(fs.rootReal, realPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return symError(ads.ErrDeviceInvalidParam.Code,
			"file path escapes the file root through a symlink: "+full)
	}
	return nil
}

// newFindCursor registers a directory walk.
// Returns its handle; caller holds fs.mu.
func (fs *FileStore) newFindCursor(entries []ads.FileFindData, startPos int) uint32 {
	for len(fs.findOrder) >= maxFindCursors {
		oldest := fs.findOrder[0]
		fs.findOrder = fs.findOrder[1:]
		delete(fs.finds, oldest)
	}
	// Skip live handles: a uint32 wrap can land on one.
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

// findStat stats one path for a GENERIC find.
// "/" or "" stat the file root; caller holds fs.mu.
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

// findChildren lists a directory's children.
// First entry returns with the fresh cursor.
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
		// readdir order is fine for the client.
		kids = append(kids, ads.FileFindData{
			FileAttributes: fileAttrs(e.IsDir()),
			Name:           e.Name(),
		})
	}
	if len(kids) == 0 {
		return nil, symError(ads.ErrDeviceNotFound.Code, "file find: empty directory")
	}
	// The first child rides this response; the
	// cursor resumes at the second.
	h := fs.newFindCursor(kids, 1)
	return fileFindDataImage(h, kids[0]), nil
}

// fileAttrs maps the directory attribute bit.
func fileAttrs(isDir bool) uint32 {
	if isDir {
		return ads.FileAttributeDirectory
	}
	return 0
}

// fileFindDataImage builds one TcFileFindData
// via the shared ads codec.
func fileFindDataImage(hFile uint32, d ads.FileFindData) []byte {
	d.HFile = hFile
	return ads.EncodeFileFindData(d)
}
