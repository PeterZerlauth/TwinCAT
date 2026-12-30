package client_test

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"github.com/PeterZerlauth/TwinCAT/internal/client"
)

// File-service client tests on the scripted fake.

// fileFindDataImage builds a TcFileFindData body
// via the shared ads codec.
func fileFindDataImage(hFile, attrs uint32, name string) []byte {
	return ads.EncodeFileFindData(ads.FileFindData{
		HFile:          hFile,
		FileAttributes: attrs,
		Name:           name,
	})
}

func TestFileOpenWriteCloseFlow(t *testing.T) {
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, offset, readSize, _, writeData := parseReadWriteReq(t, payload)
		switch group {
		case ads.IGrpSysServFOpen:
			if offset != uint32(ads.FOpenWrite|ads.FOpenEnsureDir) {
				t.Errorf("FOPEN offset = %d, want the WRITE|ENSURE_DIR flags", offset)
			}
			if string(writeData) != "/sub/hello.txt" {
				t.Errorf("FOPEN writeData = %q, want /sub/hello.txt", writeData)
			}
			if readSize != 4 {
				t.Errorf("FOPEN readSize = %d, want 4", readSize)
			}
			return &fakeResp{payload: readDataPayload([]byte{7, 0, 0, 0})}
		case ads.IGrpSysServFWrite:
			if offset != 7 {
				t.Errorf("FWRITE offset = %d, want the handle 7", offset)
			}
			if string(writeData) != "via client" {
				t.Errorf("FWRITE writeData = %q", writeData)
			}
			return &fakeResp{payload: readDataPayload(nil)}
		case ads.IGrpSysServFClose:
			if offset != 7 {
				t.Errorf("FCLOSE offset = %d, want the handle 7", offset)
			}
			return &fakeResp{payload: readDataPayload(nil)}
		}
		t.Errorf("unexpected group 0x%X", group)
		return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
	})

	f, err := c.OpenFile("/sub/hello.txt", ads.FOpenWrite|ads.FOpenEnsureDir)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if err := f.Write([]byte("via client")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestFileReadEof checks the read path and EOF.
func TestFileReadEof(t *testing.T) {
	reads := 0
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, offset, _, _, _ := parseReadWriteReq(t, payload)
		switch group {
		case ads.IGrpSysServFOpen:
			return &fakeResp{payload: readDataPayload([]byte{3, 0, 0, 0})}
		case ads.IGrpSysServFRead:
			reads++
			if offset != 3 {
				t.Errorf("FREAD offset = %d, want the handle 3", offset)
			}
			if reads == 1 {
				return &fakeResp{payload: readDataPayload([]byte("hello world"))}
			}
			// EOF: result 0, zero bytes.
			return &fakeResp{payload: readDataPayload(nil)}
		case ads.IGrpSysServFClose:
			return &fakeResp{payload: readDataPayload(nil)}
		}
		return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
	})

	f, err := c.OpenFile("/greeting.txt", ads.FOpenRead)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	data, err := f.Read(4096)
	if err != nil || string(data) != "hello world" {
		t.Fatalf("Read = (%q, %v), want (%q, nil)", data, err, "hello world")
	}
	data, err = f.Read(4096)
	if err != nil || len(data) != 0 {
		t.Errorf("Read at EOF = (%d bytes, %v), want (0, nil)", len(data), err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestFileOpenError checks a failed FOPEN code.
func TestFileOpenError(t *testing.T) {
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, _, _, _, _ := parseReadWriteReq(t, payload)
		if group != ads.IGrpSysServFOpen {
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceNotFound.Code)}
	})
	_, err := c.OpenFile("/nope.txt", ads.FOpenRead)
	if !errors.Is(err, ads.ErrDeviceNotFound) {
		t.Errorf("OpenFile error = %v, want ErrDeviceNotFound", err)
	}
}

// TestFileDeleteRename pins DELETE/RENAME shapes.
func TestFileDeleteRename(t *testing.T) {
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, offset, _, _, writeData := parseReadWriteReq(t, payload)
		switch group {
		case ads.IGrpSysServFDelete:
			if offset != uint32(ads.FOpenRead|ads.FOpenEnableDir) {
				t.Errorf("FDELETE offset = %d, want the READ|ENABLE_DIR flags", offset)
			}
			if string(writeData) != "/gone.txt" {
				t.Errorf("FDELETE writeData = %q, want /gone.txt", writeData)
			}
			return &fakeResp{payload: readDataPayload(nil)}
		case ads.IGrpSysServFRename:
			if string(writeData) != "/a.txt\x00/b.txt\x00" {
				t.Errorf("FRENAME writeData = %q, want the NUL-terminated pair", writeData)
			}
			return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceExists.Code)}
		}
		return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
	})

	if err := c.DeleteFile("/gone.txt", ads.FOpenRead|ads.FOpenEnableDir); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	err := c.RenameFile("/a.txt", "/b.txt", ads.FOpenEnableDir)
	if !errors.Is(err, ads.ErrDeviceExists) {
		t.Errorf("RenameFile error = %v, want ErrDeviceExists", err)
	}
}

// TestFileFindStat checks FindFirst's stat parse.
func TestFileFindStat(t *testing.T) {
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, offset, _, _, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpSysServFFind || offset != 1 {
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		if string(writeData) != "/sub" {
			t.Errorf("FFILEFIND writeData = %q, want /sub", writeData)
		}
		return &fakeResp{payload: readDataPayload(
			fileFindDataImage(0, ads.FileAttributeDirectory, "sub"))}
	})
	item, err := c.FindFirst("/sub")
	if err != nil {
		t.Fatalf("FindFirst: %v", err)
	}
	if item.Name != "sub" || !item.IsDirectory() || item.HFile != 0 {
		t.Errorf("FindFirst = %+v, want name sub, directory, hFile 0", item)
	}
}

// TestFileFindNextWalk checks the directory cursor.
func TestFileFindNextWalk(t *testing.T) {
	calls := 0
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, offset, _, _, _ := parseReadWriteReq(t, payload)
		if group != ads.IGrpSysServFFind {
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		calls++
		switch offset {
		case 1: // FindFirst "/*": first child + cursor 5
			return &fakeResp{payload: readDataPayload(
				fileFindDataImage(5, 0, "a.txt"))}
		case 5: // FindNext: second child (a directory), cursor 5
			if calls == 2 {
				return &fakeResp{payload: readDataPayload(
					fileFindDataImage(5, ads.FileAttributeDirectory, "sub"))}
			}
			// Third call: end of directory.
			return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceNotFound.Code)}
		}
		return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceNotFound.Code)}
	})

	first, err := c.FindFirst("/*")
	if err != nil {
		t.Fatalf("FindFirst: %v", err)
	}
	if first.Name != "a.txt" || first.HFile != 5 {
		t.Fatalf("FindFirst = %+v, want a.txt with cursor 5", first)
	}
	next, err := c.FindNext(5)
	if err != nil {
		t.Fatalf("FindNext: %v", err)
	}
	if next.Name != "sub" || !next.IsDirectory() {
		t.Errorf("FindNext = %+v, want directory sub", next)
	}
	if _, err := c.FindNext(5); !errors.Is(err, ads.ErrDeviceNotFound) {
		t.Errorf("FindNext at end = %v, want ErrDeviceNotFound", err)
	}
}

// TestFileFindTraversal checks the Find order.
func TestFileFindTraversal(t *testing.T) {
	// Scripted tree: /dir with a.txt and sub/b.txt.
	nextOf5 := false
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, offset, _, _, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpSysServFFind {
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		if offset == 1 {
			switch string(writeData) {
			case "/dir":
				return &fakeResp{payload: readDataPayload(
					fileFindDataImage(0, ads.FileAttributeDirectory, "dir"))}
			case "/dir/*":
				return &fakeResp{payload: readDataPayload(
					fileFindDataImage(5, 0, "a.txt"))}
			case "/dir/sub":
				return &fakeResp{payload: readDataPayload(
					fileFindDataImage(0, ads.FileAttributeDirectory, "sub"))}
			case "/dir/sub/*":
				return &fakeResp{payload: readDataPayload(
					fileFindDataImage(9, 0, "b.txt"))}
			}
			return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceNotFound.Code)}
		}
		// Cursor calls: /dir's listing continues, then ends.
		if offset == 5 && !nextOf5 {
			nextOf5 = true
			return &fakeResp{payload: readDataPayload(
				fileFindDataImage(5, ads.FileAttributeDirectory, "sub"))}
		}
		return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceNotFound.Code)}
	})
	var got []string
	err := c.Find("/dir", 10, func(e client.FindEntry) error {
		got = append(got, e.Path)
		return nil
	})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	want := []string{"/dir", "/dir/a.txt", "/dir/sub", "/dir/sub/b.txt"}
	if len(got) != len(want) {
		t.Fatalf("Find reported %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestFileFindMaxDepth: depth 0 skips the descent.
func TestFileFindMaxDepth(t *testing.T) {
	var queries int
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, offset, _, _, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpSysServFFind {
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		queries++
		if offset != 1 || string(writeData) != "/dir" {
			t.Errorf("unexpected FFILEFIND offset %d path %q", offset, writeData)
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		return &fakeResp{payload: readDataPayload(
			fileFindDataImage(0, ads.FileAttributeDirectory, "dir"))}
	})

	var count int
	if err := c.Find("/dir", 0, func(client.FindEntry) error { count++; return nil }); err != nil {
		t.Fatalf("Find: %v", err)
	}
	if count != 1 || queries != 1 {
		t.Errorf("maxdepth 0: %d entries, %d queries, want 1 and 1", count, queries)
	}
}

// TestFileFindMissingBase: a missing base fails Find.
func TestFileFindMissingBase(t *testing.T) {
	c := rpcTestClient(t, func(_ ads.Header, payload []byte) *fakeResp {
		group, _, _, _, _ := parseReadWriteReq(t, payload)
		if group != ads.IGrpSysServFFind {
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceNotFound.Code)}
	})
	err := c.Find("/nope", 10, func(client.FindEntry) error { return nil })
	if !errors.Is(err, ads.ErrDeviceNotFound) {
		t.Errorf("Find on missing base = %v, want ErrDeviceNotFound", err)
	}
}
