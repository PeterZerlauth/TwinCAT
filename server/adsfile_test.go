package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// fileServer returns a server with the file service rooted at a fresh
// temp directory.
func fileServer(t *testing.T) (*Server, string) {
	t.Helper()
	s := testServer(t)
	root := t.TempDir()
	if err := s.SetFileRoot(root); err != nil {
		t.Fatalf("SetFileRoot: %v", err)
	}
	return s, root
}

// fileResp splits a READ_WRITE response into result and data.
func fileResp(t *testing.T, payload []byte) (uint32, []byte) {
	t.Helper()
	if len(payload) < 8 {
		t.Fatalf("payload = %d bytes, want >= 8", len(payload))
	}
	return u32At(payload, 0), payload[8:]
}

// openTestFile runs FOPEN and returns the handle, failing on error.
func openTestFile(t *testing.T, s *Server, path string, flags ads.FOpenFlags) uint32 {
	t.Helper()
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFOpen, uint32(flags), 4, []byte(path)...))
	result, data := fileResp(t, payload)
	if result != 0 {
		t.Fatalf("FOPEN %q: result = 0x%X, want 0", path, result)
	}
	if len(data) != 4 {
		t.Fatalf("FOPEN %q: data = %d bytes, want 4", path, len(data))
	}
	return u32At(data, 0)
}

// writeFileF opens path for write (truncate), writes data and closes.
func writeFileF(t *testing.T, s *Server, path, data string) {
	t.Helper()
	h := openTestFile(t, s, path, ads.FOpenWrite|ads.FOpenPlus|ads.FOpenEnsureDir)
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFWrite, h, 0, []byte(data)...))
	if result, _ := fileResp(t, payload); result != 0 {
		t.Fatalf("FWRITE %q: result = 0x%X, want 0", path, result)
	}
	if _, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFClose, h, 0)); func() bool {
		r, _ := fileResp(t, payload)
		return r != 0
	}() {
		t.Fatalf("FCLOSE %q failed", path)
	}
}

// TestFileServiceDisabled checks the file groups answer
// ErrServiceNotSupported until SetFileRoot names a root.
func TestFileServiceDisabled(t *testing.T) {
	s := testServer(t) // no SetFileRoot
	for _, group := range []uint32{
		ads.IGrpSysServFOpen, ads.IGrpSysServFClose, ads.IGrpSysServFRead,
		ads.IGrpSysServFWrite, ads.IGrpSysServFDelete, ads.IGrpSysServFRename,
		ads.IGrpSysServFFind,
	} {
		_, payload := call(t, s, ads.CmdReadWrite, rwPayload(group, 0, 0))
		if got := u32At(payload, 0); got != ads.ErrServiceNotSupported.Code {
			t.Errorf("group %d: result = 0x%X, want ErrServiceNotSupported 0x%X",
				group, got, ads.ErrServiceNotSupported.Code)
		}
	}
}

// TestFileOpenReadClose drives the AdsFile read path: FOPEN read mode
// yields a handle, FREAD returns the content, a second FREAD hits EOF as
// success with zero bytes (the AdsFile::Read loop's stop condition), and
// FCLOSE retires the handle.
func TestFileOpenReadClose(t *testing.T) {
	s, root := fileServer(t)
	if err := os.WriteFile(filepath.Join(root, "greeting.txt"), []byte("hello world"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	h := openTestFile(t, s, "/greeting.txt", ads.FOpenRead)
	_, payload := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFRead, h, 4096))
	result, data := fileResp(t, payload)
	if result != 0 || string(data) != "hello world" {
		t.Fatalf("FREAD = (0x%X, %q), want (0, %q)", result, data, "hello world")
	}

	// EOF: result 0 with zero bytes, never an error.
	_, payload = call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFRead, h, 4096))
	if result, data := fileResp(t, payload); result != 0 || len(data) != 0 {
		t.Errorf("FREAD at EOF = (0x%X, %d bytes), want (0, 0)", result, len(data))
	}

	// A read clamped by ReadSize returns at most that many bytes.
	h2 := openTestFile(t, s, "/greeting.txt", ads.FOpenRead)
	_, payload = call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFRead, h2, 5))
	if result, data := fileResp(t, payload); result != 0 || string(data) != "hello" {
		t.Errorf("FREAD size 5 = (0x%X, %q), want (0, %q)", result, data, "hello")
	}

	if _, payload := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFClose, h, 0)); func() bool {
		r, _ := fileResp(t, payload)
		return r != 0
	}() {
		t.Fatal("FCLOSE failed")
	}
	// The handle is gone: close and read both report ErrDeviceNotFound.
	_, payload = call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFClose, h, 0))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("FCLOSE after close = 0x%X, want ErrDeviceNotFound", got)
	}
	_, payload = call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFRead, h, 16))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("FREAD after close = 0x%X, want ErrDeviceNotFound", got)
	}
	_ = h2
}

// TestFileWriteTruncateAppend checks write-mode FOPEN semantics: WRITE
// truncates, APPEND appends, and ENSURE_DIR creates missing parent
// directories — the flag combinations adstool file write sends.
func TestFileWriteTruncateAppend(t *testing.T) {
	s, root := fileServer(t)

	// WRITE (without APPEND) truncates an existing file.
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("OLD CONTENT LONGER"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	writeFileF(t, s, "/f.txt", "new")
	got, err := os.ReadFile(filepath.Join(root, "f.txt"))
	if err != nil || string(got) != "new" {
		t.Fatalf("after truncate-write: %q, %v", got, err)
	}

	// APPEND adds at the end.
	h := openTestFile(t, s, "/f.txt", ads.FOpenWrite|ads.FOpenAppend|ads.FOpenPlus)
	if _, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFWrite, h, 0, []byte("-more")...)); func() bool {
		r, _ := fileResp(t, payload)
		return r != 0
	}() {
		t.Fatal("FWRITE append failed")
	}
	if _, payload := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFClose, h, 0)); func() bool {
		r, _ := fileResp(t, payload)
		return r != 0
	}() {
		t.Fatal("FCLOSE failed")
	}
	got, err = os.ReadFile(filepath.Join(root, "f.txt"))
	if err != nil || string(got) != "new-more" {
		t.Fatalf("after append: %q, %v", got, err)
	}

	// ENSURE_DIR creates missing parents on a write open.
	writeFileF(t, s, "/sub/dir/deep.txt", "deep")
	got, err = os.ReadFile(filepath.Join(root, "sub/dir/deep.txt"))
	if err != nil || string(got) != "deep" {
		t.Fatalf("after ENSURE_DIR write: %q, %v", got, err)
	}
}

// TestFileOpenErrors covers the FOPEN failure paths: a missing file in
// read mode is ErrDeviceNotFound (the 1804 adstool shows after a delete),
// a directory needs ENABLE_DIR, an empty path is rejected, and paths that
// escape the root never leave the jail.
func TestFileOpenErrors(t *testing.T) {
	s, root := fileServer(t)
	if err := os.Mkdir(filepath.Join(root, "adir"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Missing file, read mode: ErrDeviceNotFound.
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFOpen, uint32(ads.FOpenRead), 4, []byte("/nope.txt")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("FOPEN missing = 0x%X, want ErrDeviceNotFound", got)
	}

	// Directory without ENABLE_DIR: rejected; with it: a handle.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFOpen, uint32(ads.FOpenRead), 4, []byte("/adir")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("FOPEN dir without ENABLE_DIR = 0x%X, want ErrDeviceInvalidParam", got)
	}
	openTestFile(t, s, "/adir", ads.FOpenRead|ads.FOpenEnableDir)

	// Empty path.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFOpen, uint32(ads.FOpenRead), 4))
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("FOPEN empty path = 0x%X, want ErrDeviceInvalidParam", got)
	}

	// Escape attempts are rejected and create nothing outside the root.
	for _, bad := range []string{"/../escape.txt", "/../../escape.txt", "a/../../../escape.txt"} {
		_, payload = call(t, s, ads.CmdReadWrite,
			rwPayload(ads.IGrpSysServFOpen, uint32(ads.FOpenWrite|ads.FOpenEnsureDir), 4, []byte(bad)...))
		if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
			t.Errorf("FOPEN %q = 0x%X, want ErrDeviceInvalidParam", bad, got)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.txt")); err == nil {
		t.Error("escape created a file outside the root")
	}

	// Backslashes are Windows separators: "\greet.txt" opens the same
	// file as "/greet.txt".
	writeFileF(t, s, "/greet.txt", "win")
	h := openTestFile(t, s, `\greet.txt`, ads.FOpenRead)
	_, payload = call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSysServFRead, h, 16))
	if result, data := fileResp(t, payload); result != 0 || string(data) != "win" {
		t.Errorf("backslash path FREAD = (0x%X, %q), want (0, %q)", result, data, "win")
	}
}

// TestFileDelete checks FDELETE: an existing file (and an empty directory)
// goes away, a missing path is ErrDeviceNotFound.
func TestFileDelete(t *testing.T) {
	s, root := fileServer(t)
	writeFileF(t, s, "/gone.txt", "x")
	if err := os.Mkdir(filepath.Join(root, "emptydir"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	flags := uint32(ads.FOpenRead | ads.FOpenEnableDir) // what adstool file delete sends
	for _, path := range []string{"/gone.txt", "/emptydir"} {
		_, payload := call(t, s, ads.CmdReadWrite,
			rwPayload(ads.IGrpSysServFDelete, flags, 0, []byte(path)...))
		if result, _ := fileResp(t, payload); result != 0 {
			t.Errorf("FDELETE %s = 0x%X, want 0", path, result)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "gone.txt")); !os.IsNotExist(err) {
		t.Errorf("gone.txt still exists: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "emptydir")); !os.IsNotExist(err) {
		t.Errorf("emptydir still exists: %v", err)
	}

	// Missing path: ErrDeviceNotFound.
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFDelete, flags, 0, []byte("/missing")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("FDELETE missing = 0x%X, want ErrDeviceNotFound", got)
	}
}

// TestFileRename checks FRENAME: the NUL-paired write data, the
// OVERWRITE gate on an existing destination (ErrDeviceExists without it),
// and malformed payloads.
func TestFileRename(t *testing.T) {
	s, root := fileServer(t)
	writeFileF(t, s, "/a.txt", "A")
	writeFileF(t, s, "/b.txt", "B")

	// Source missing: ErrDeviceNotFound.
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFRename, uint32(ads.FOpenEnableDir), 0, []byte("/nope\x00/b.txt\x00")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("FRENAME missing source = 0x%X, want ErrDeviceNotFound", got)
	}

	// Destination exists, no OVERWRITE: ErrDeviceExists.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFRename, uint32(ads.FOpenEnableDir), 0, []byte("/a.txt\x00/b.txt\x00")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceExists.Code {
		t.Errorf("FRENAME onto existing = 0x%X, want ErrDeviceExists", got)
	}

	// With OVERWRITE: the rename replaces the destination.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFRename, uint32(ads.FOpenEnableDir|ads.FOpenOverwrite), 0,
			[]byte("/a.txt\x00/b.txt\x00")...))
	if result, _ := fileResp(t, payload); result != 0 {
		t.Fatalf("FRENAME --overwrite = 0x%X, want 0", result)
	}
	got, err := os.ReadFile(filepath.Join(root, "b.txt"))
	if err != nil || string(got) != "A" {
		t.Fatalf("b.txt after overwrite rename = %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Errorf("a.txt still exists: %v", err)
	}

	// Malformed write data (no trailing NUL, empty source).
	for _, bad := range []string{"/a\x00/b", "\x00/b.txt\x00"} {
		_, payload = call(t, s, ads.CmdReadWrite,
			rwPayload(ads.IGrpSysServFRename, uint32(ads.FOpenEnableDir), 0, []byte(bad)...))
		if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
			t.Errorf("FRENAME %q = 0x%X, want ErrDeviceInvalidParam", bad, got)
		}
	}
}

// findEntry parses one FFILEFIND response, failing on an error result.
func findEntry(t *testing.T, payload []byte) ads.FileFindData {
	t.Helper()
	result, data := fileResp(t, payload)
	if result != 0 {
		t.Fatalf("FFILEFIND: result = 0x%X, want 0", result)
	}
	item, err := ads.ParseFileFindData(data)
	if err != nil {
		t.Fatalf("ParseFileFindData: %v", err)
	}
	return item
}

// TestFileFindStat checks the GENERIC (offset 1) stat path: a file, a
// directory (attribute bit), the root ("/"), and the failure codes.
func TestFileFindStat(t *testing.T) {
	s, root := fileServer(t)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFileF(t, s, "/top.txt", "t")

	// Stat a file.
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte("/top.txt")...))
	item := findEntry(t, payload)
	if item.Name != "top.txt" || item.IsDirectory() || item.HFile != 0 {
		t.Errorf("stat top.txt = %+v, want name top.txt, not dir, hFile 0", item)
	}

	// Stat a directory: the attribute bit is set.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte("/sub")...))
	item = findEntry(t, payload)
	if item.Name != "sub" || !item.IsDirectory() {
		t.Errorf("stat sub = %+v, want name sub, directory", item)
	}

	// Stat the root: "/" works (the wire cannot distinguish an empty
	// path from a missing argument — both are an empty write data).
	for _, p := range []string{"/"} {
		_, payload = call(t, s, ads.CmdReadWrite,
			rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte(p)...))
		item = findEntry(t, payload)
		if !item.IsDirectory() || item.Name != filepath.Base(root) {
			t.Errorf("stat %q = %+v, want root dir %s", p, item, filepath.Base(root))
		}
	}

	// Missing path: ErrDeviceNotFound — the 1804 adstool file find
	// surfaces for a non-existent base path.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte("/missing")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("find missing = 0x%X, want ErrDeviceNotFound", got)
	}

	// Offset 0 and a missing path argument are rejected.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 0, ads.FileFindDataSize, []byte("/top.txt")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("find offset 0 = 0x%X, want ErrDeviceInvalidParam", got)
	}
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize))
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("find without path = 0x%X, want ErrDeviceInvalidParam", got)
	}
}

// TestFileFindChildren walks a directory listing exactly the way
// AdsFile::Find does: a GENERIC "/*" call returns the first child plus a
// cursor handle, cursor calls return the rest, and ErrDeviceNotFound ends
// the listing.
func TestFileFindChildren(t *testing.T) {
	s, root := fileServer(t)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFileF(t, s, "/top.txt", "t")
	writeFileF(t, s, "/sub/a.txt", "a")

	// First child: GENERIC with "/*" (os.ReadDir is sorted: sub < top.txt).
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte("/*")...))
	first := findEntry(t, payload)
	if first.HFile < 2 {
		t.Fatalf("first child HFile = %d, want a cursor >= 2", first.HFile)
	}
	if first.Name != "sub" || !first.IsDirectory() {
		t.Errorf("first child = %+v, want directory sub", first)
	}

	// Follow the cursor to the end: every remaining child exactly once,
	// then ErrDeviceNotFound (a cursor starting at the first child would
	// repeat it — the adstool find round trip caught that).
	seen := []string{first.Name}
	for {
		_, payload = call(t, s, ads.CmdReadWrite,
			rwPayload(ads.IGrpSysServFFind, first.HFile, ads.FileFindDataSize))
		result, _ := fileResp(t, payload)
		if result == ads.ErrDeviceNotFound.Code {
			break // end of directory — the client's stop condition
		}
		if result != 0 {
			t.Fatalf("cursor FFILEFIND: result = 0x%X, want 0", result)
		}
		item := findEntry(t, payload)
		seen = append(seen, item.Name)
	}
	if len(seen) != 2 || seen[0] != "sub" || seen[1] != "top.txt" {
		t.Errorf("children = %v, want [sub top.txt] in order, no repeats", seen)
	}

	// The exhausted cursor is gone: a further call is ErrDeviceNotFound.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, first.HFile, ads.FileFindDataSize))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("exhausted cursor = 0x%X, want ErrDeviceNotFound", got)
	}
}

// TestFileFindEmptyDir checks an empty directory's "/*" listing answers
// ErrDeviceNotFound — the code AdsFile::Find treats as "no entries".
func TestFileFindEmptyDir(t *testing.T) {
	s, root := fileServer(t)
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte("/empty/*")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("empty dir listing = 0x%X, want ErrDeviceNotFound", got)
	}
	// A "/*" on a non-directory is also ErrDeviceNotFound.
	_, payload = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte("/top.txt/*")...))
	if got := u32At(payload, 0); got != ads.ErrDeviceNotFound.Code {
		t.Errorf("file/* listing = 0x%X, want ErrDeviceNotFound", got)
	}
}
