package client

import (
	"encoding/binary"
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// File is an open file on the server's file service — the Go counterpart
// of AdsLib's AdsFile (AdsFile.h): a handle obtained from Client.OpenFile
// (AdsDevice::OpenFile, index group SYSTEMSERVICE_FOPEN) that Read, Write
// and Close drive until the file is closed. The AdsFile destructor closes
// the handle; call Close explicitly (or defer it) here.
type File struct {
	c      *Client
	handle uint32
}

// OpenFile opens path on the server's file service and returns the open
// handle (AdsDevice::OpenFile, AdsFile.cpp's constructor): FOPEN carries
// the flags in the offset and the path in the write data, the response is
// the 4-byte handle. A response other than 4 bytes is a protocol
// violation (the C++ client throws ADSERR_DEVICE_INVALIDDATA for it too).
func (c *Client) OpenFile(path string, flags ads.FOpenFlags) (*File, error) {
	data, err := c.ReadWrite(ads.IGrpSysServFOpen, uint32(flags), 4, []byte(path))
	if err != nil {
		return nil, err
	}
	if len(data) != 4 {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.OpenFile")
	}
	return &File{c: c, handle: binary.LittleEndian.Uint32(data)}, nil
}

// Close releases the handle (AdsDevice::CloseFile, the AdsFile
// destructor's job). The File must not be used afterwards; a second Close
// reports the server's answer for the retired handle.
func (f *File) Close() error {
	_, err := f.c.ReadWrite(ads.IGrpSysServFClose, f.handle, 0, nil)
	f.handle = 0
	return err
}

// Read returns up to size bytes from the file's current position
// (AdsFile::Read). Reaching the end of the file is success with fewer —
// or zero — bytes, never an error: the AdsFile::Read loop (and adstool
// file read) runs until bytesRead hits 0.
func (f *File) Read(size uint32) ([]byte, error) {
	return f.c.ReadWrite(ads.IGrpSysServFRead, f.handle, size, nil)
}

// Write appends data at the file's current position (AdsFile::Write).
func (f *File) Write(data []byte) error {
	_, err := f.c.ReadWrite(ads.IGrpSysServFWrite, f.handle, 0, data)
	return err
}

// DeleteFile removes path (AdsFile::Delete, SYSTEMSERVICE_FDELETE). The
// flags ride in the offset (adstool sends READ|ENABLE_DIR); a missing
// path fails with ads.ErrDeviceNotFound — the 1804 adstool shows after a
// delete.
func (c *Client) DeleteFile(path string, flags ads.FOpenFlags) error {
	_, err := c.ReadWrite(ads.IGrpSysServFDelete, uint32(flags), 0, []byte(path))
	return err
}

// RenameFile renames source to destination (AdsFile::Rename,
// SYSTEMSERVICE_FRENAME). The write data is the two paths, each NUL-
// terminated: "<source>\0<destination>\0". Without the OVERWRITE flag an
// existing destination fails with ads.ErrDeviceExists.
func (c *Client) RenameFile(source, destination string, flags ads.FOpenFlags) error {
	buf := make([]byte, 0, len(source)+len(destination)+2)
	buf = append(buf, source...)
	buf = append(buf, 0)
	buf = append(buf, destination...)
	buf = append(buf, 0)
	_, err := c.ReadWrite(ads.IGrpSysServFRename, uint32(flags), 0, buf)
	return err
}

// FindEntry is one entry reported by Find: Path is the full path as
// AdsFile::Find prints it, Item the parsed TcFileFindData.
type FindEntry struct {
	Path string
	Item ads.FileFindData
}

// FindFirst stats path or fetches a directory's first child (the static
// FindFirst of AdsFile.cpp): the offset is GENERIC (1) and the path rides
// in the write data. Without a "/*" suffix the entry describes the path
// itself (HFile 0, no cursor); with "/*" it is the directory's first
// child and HFile is the cursor FindNext advances. A missing path — or an
// empty directory for the "/*" form — fails with ads.ErrDeviceNotFound
// (1804), the code AdsFile::Find treats as "no entries".
func (c *Client) FindFirst(path string) (ads.FileFindData, error) {
	data, err := c.ReadWrite(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte(path))
	if err != nil {
		return ads.FileFindData{}, err
	}
	return ads.ParseFileFindData(data)
}

// FindNext returns the directory entry behind cursor (the static FindNext
// of AdsFile.cpp). The end of the directory fails with
// ads.ErrDeviceNotFound — Find's stop condition. A short response is a
// protocol violation (the C++ client throws ADSERR_DEVICE_INVALIDDATA for
// bytesRead != sizeof(TcFileFindData)).
func (c *Client) FindNext(cursor uint32) (ads.FileFindData, error) {
	data, err := c.ReadWrite(ads.IGrpSysServFFind, cursor, ads.FileFindDataSize, nil)
	if err != nil {
		return ads.FileFindData{}, err
	}
	return ads.ParseFileFindData(data)
}

// Find walks the file tree below basePath breadth-first and reports every
// entry to fn — the Go counterpart of AdsFile::Find (AdsFile.cpp:102):
// the base path itself first, then each directory's children (files
// reported as found, directories queued for a later visit), descending
// while depth < maxdepth. A missing base path fails with
// ads.ErrDeviceNotFound (AdsFile::Find returns 1804); an empty directory
// simply has no children. fn may stop the walk by returning an error,
// which Find returns unchanged.
func (c *Client) Find(basePath string, maxdepth uint, fn func(FindEntry) error) error {
	type pending struct {
		depth uint
		path  string
	}
	queue := []pending{{0, basePath}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		item, err := c.FindFirst(cur.path)
		if err != nil {
			return err // AdsFile::Find bails out with 1804 on a missing path
		}
		if err := fn(FindEntry{Path: cur.path, Item: item}); err != nil {
			return err
		}
		if !item.IsDirectory() || cur.depth >= maxdepth {
			continue
		}

		// Children of cur.path: the "/*" form of FindFirst, then the
		// cursor loop. An empty directory's 1804 ends the child list.
		child, err := c.FindFirst(cur.path + "/*")
		if err != nil {
			if errors.Is(err, ads.ErrDeviceNotFound) {
				continue
			}
			return err
		}
		for {
			childPath := cur.path + "/" + child.Name
			if child.IsDirectory() {
				queue = append(queue, pending{cur.depth + 1, childPath})
			} else if err := fn(FindEntry{Path: childPath, Item: child}); err != nil {
				return err
			}
			next, err := c.FindNext(child.HFile)
			if err != nil {
				if errors.Is(err, ads.ErrDeviceNotFound) {
					break // end of directory — Find's stop condition
				}
				return err
			}
			child = next
		}
	}
	return nil
}
