package client

import (
	"encoding/binary"
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// File is an open file on the server's file service,
// from Client.OpenFile; call Close when done.
type File struct {
	c      *Client
	handle uint32
}

// OpenFile opens path on the server's file service
// and returns the open handle.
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

// Close releases the file handle (SYSTEMSERVICE_FCLOSE).
// The File must not be used afterwards.
func (f *File) Close() error {
	_, err := f.c.ReadWrite(ads.IGrpSysServFClose, f.handle, 0, nil)
	f.handle = 0
	return err
}

// Read returns up to size bytes from the file's
// current position; EOF is success, not an error.
func (f *File) Read(size uint32) ([]byte, error) {
	return f.c.ReadWrite(ads.IGrpSysServFRead, f.handle, size, nil)
}

// Write appends data at the file's current position.
func (f *File) Write(data []byte) error {
	_, err := f.c.ReadWrite(ads.IGrpSysServFWrite, f.handle, 0, data)
	return err
}

// DeleteFile removes path (SYSTEMSERVICE_FDELETE);
// a missing path fails with ErrDeviceNotFound.
func (c *Client) DeleteFile(path string, flags ads.FOpenFlags) error {
	_, err := c.ReadWrite(ads.IGrpSysServFDelete, uint32(flags), 0, []byte(path))
	return err
}

// RenameFile renames source to destination; the write
// data is the two NUL-terminated paths.
func (c *Client) RenameFile(source, destination string, flags ads.FOpenFlags) error {
	buf := make([]byte, 0, len(source)+len(destination)+2)
	buf = append(buf, source...)
	buf = append(buf, 0)
	buf = append(buf, destination...)
	buf = append(buf, 0)
	_, err := c.ReadWrite(ads.IGrpSysServFRename, uint32(flags), 0, buf)
	return err
}

// FindEntry is one entry reported by Find: Path is
// the full path, Item the parsed TcFileFindData.
type FindEntry struct {
	Path string
	Item ads.FileFindData
}

// FindFirst stats path or fetches a directory's first
// child; a "/*" suffix selects the child form.
func (c *Client) FindFirst(path string) (ads.FileFindData, error) {
	data, err := c.ReadWrite(ads.IGrpSysServFFind, 1, ads.FileFindDataSize, []byte(path))
	if err != nil {
		return ads.FileFindData{}, err
	}
	return ads.ParseFileFindData(data)
}

// FindNext returns the entry behind cursor; end of
// directory fails with ads.ErrDeviceNotFound.
func (c *Client) FindNext(cursor uint32) (ads.FileFindData, error) {
	data, err := c.ReadWrite(ads.IGrpSysServFFind, cursor, ads.FileFindDataSize, nil)
	if err != nil {
		return ads.FileFindData{}, err
	}
	return ads.ParseFileFindData(data)
}

// Find walks the file tree below basePath breadth-first
// and reports every entry to fn.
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
			return err // missing path: bail out with 1804
		}
		if err := fn(FindEntry{Path: cur.path, Item: item}); err != nil {
			return err
		}
		if !item.IsDirectory() || cur.depth >= maxdepth {
			continue
		}

		// An empty directory's 1804 ends the child list.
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
					break // end of directory
				}
				return err
			}
			child = next
		}
	}
	return nil
}
