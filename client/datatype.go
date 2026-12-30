package client

import (
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// dtChunkSize is the chunk size for chunked data type
// blob reads (mirrors the C# loader's 64 KiB chunks).
const dtChunkSize = 65536

// readUploadInfo fetches the upload info, preferring the
// v2/v3 group 0xF00F and falling back to the legacy v1
// group 0xF00C (C# ReadWithFallback semantics).
func (c *Client) readUploadInfo() (ads.UploadInfo, error) {
	req := ads.ReadRequest{IGroup: ads.IGrpSymUploadInfo2, Size: 64}
	_, payload, err := c.request(ads.CmdRead, req.Encode())
	if err == nil {
		rr, perr := ads.ParseReadResponse(payload)
		if perr == nil && rr.Result == 0 {
			return ads.ParseUploadInfo(rr.Data)
		}
	}
	// Legacy servers only know the v1 group.
	req = ads.ReadRequest{IGroup: ads.IGrpSymUploadInfo, Size: 64}
	_, payload, err = c.request(ads.CmdRead, req.Encode())
	if err != nil {
		return ads.UploadInfo{}, err
	}
	rr, err := ads.ParseReadResponse(payload)
	if err != nil {
		return ads.UploadInfo{}, err
	}
	if rr.Result != 0 {
		return ads.UploadInfo{}, ads.Check(rr.Result, "client.readUploadInfo")
	}
	return ads.ParseUploadInfo(rr.Data)
}

// ListDataTypes returns the server's named PLC data types:
// the upload info (0xF00F, v1 fallback 0xF00C) then the
// 0xF00E type blob. Servers without a type registry yield
// no entries. Large blobs are read in chunks, resuming by
// entry index.
func (c *Client) ListDataTypes() ([]symbol.DataTypeEntry, error) {
	info, err := c.readUploadInfo()
	if err != nil {
		return nil, err
	}
	if info.DataTypeCount == 0 || info.DataTypesBlobSize == 0 {
		return nil, nil
	}

	// Single read when the whole blob fits one chunk.
	if info.DataTypesBlobSize < dtChunkSize {
		req := ads.ReadRequest{
			IGroup: ads.IGrpSymDTUpload,
			Size:   info.DataTypesBlobSize,
		}
		data, err := c.readDTChunk(req)
		if err != nil {
			return nil, err
		}
		entries, err := symbol.ParseDataTypeEntries(data)
		if err != nil {
			return nil, err
		}
		if uint32(len(entries)) != info.DataTypeCount {
			return nil, fmt.Errorf(
				"client: data type count %d, info says %d",
				len(entries), info.DataTypeCount)
		}
		return entries, nil
	}

	// Chunked: the offset's high bit marks a resume; the
	// low 31 bits carry the first entry index.
	var entries []symbol.DataTypeEntry
	parsed := uint32(0)
	for parsed < info.DataTypeCount {
		req := ads.ReadRequest{
			IGroup: ads.IGrpSymDTUpload,
			Size:   dtChunkSize,
		}
		if parsed > 0 {
			req.IOffset = 0x80000000 | parsed
		}
		data, err := c.readDTChunk(req)
		if err != nil {
			return nil, err
		}
		chunk, err := symbol.ParseDataTypeEntries(data)
		if err != nil {
			return nil, err
		}
		if len(chunk) == 0 {
			return nil, errors.New("client: data type upload stalled")
		}
		entries = append(entries, chunk...)
		parsed += uint32(len(chunk))
	}
	if uint32(len(entries)) != info.DataTypeCount {
		return nil, fmt.Errorf(
			"client: data type count %d, info says %d",
			len(entries), info.DataTypeCount)
	}
	return entries, nil
}

// readDTChunk performs one data type blob read request.
func (c *Client) readDTChunk(req ads.ReadRequest) ([]byte, error) {
	_, payload, err := c.request(ads.CmdRead, req.Encode())
	if err != nil {
		return nil, err
	}
	rr, err := ads.ParseReadResponse(payload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		return nil, ads.Check(rr.Result, "client.ListDataTypes")
	}
	return rr.Data, nil
}
