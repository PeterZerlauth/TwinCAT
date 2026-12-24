package ads

import (
	"encoding/binary"
	"fmt"
)

// Private control-plane payloads, shared by the client, the server and the
// router (see cmd.go: CmdOpenPort / CmdClosePort / CmdRegisterPort). These
// are NOT part of the standard ADS protocol; they exist only between our
// processes and our private router.

// OpenPortRequest is the payload of a CmdOpenPort request: the NetId the
// client wants its port bound to (normally the router's own NetId).
type OpenPortRequest struct {
	NetId NetId
}

// Encode serializes the request payload (6 bytes).
func (o OpenPortRequest) Encode() []byte {
	b := make([]byte, 6)
	copy(b, o.NetId[:])
	return b
}

// ParseOpenPortRequest parses a CmdOpenPort request payload.
func ParseOpenPortRequest(payload []byte) (OpenPortRequest, error) {
	var o OpenPortRequest
	if len(payload) < 6 {
		return o, fmt.Errorf("ads: open-port request too short: %d < 6", len(payload))
	}
	copy(o.NetId[:], payload[:6])
	return o, nil
}

// OpenPortResponse is the payload of a CmdOpenPort response: an ADS result
// code (0 = ok) and the allocated client port.
type OpenPortResponse struct {
	Result uint32
	Port   uint16
}

// Encode serializes the response payload (6 bytes).
func (o OpenPortResponse) Encode() []byte {
	b := make([]byte, 6)
	binary.LittleEndian.PutUint32(b[0:4], o.Result)
	binary.LittleEndian.PutUint16(b[4:6], o.Port)
	return b
}

// ParseOpenPortResponse parses a CmdOpenPort response payload.
func ParseOpenPortResponse(payload []byte) (OpenPortResponse, error) {
	var o OpenPortResponse
	if len(payload) < 6 {
		return o, fmt.Errorf("ads: open-port response too short: %d < 6", len(payload))
	}
	o.Result = binary.LittleEndian.Uint32(payload[0:4])
	o.Port = binary.LittleEndian.Uint16(payload[4:6])
	return o, nil
}

// ClosePortRequest is the payload of a CmdClosePort request: the client port
// to release.
type ClosePortRequest struct {
	Port uint16
}

// Encode serializes the request payload (2 bytes).
func (c ClosePortRequest) Encode() []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, c.Port)
	return b
}

// ParseClosePortRequest parses a CmdClosePort request payload.
func ParseClosePortRequest(payload []byte) (ClosePortRequest, error) {
	var c ClosePortRequest
	if len(payload) < 2 {
		return c, fmt.Errorf("ads: close-port request too short: %d < 2", len(payload))
	}
	c.Port = binary.LittleEndian.Uint16(payload)
	return c, nil
}

// ResultResponse is the payload of control-plane responses that carry only
// an ADS result code (CmdClosePort, CmdRegisterPort): 4 bytes.
type ResultResponse struct {
	Result uint32
}

// Encode serializes the response payload (4 bytes).
func (r ResultResponse) Encode() []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, r.Result)
	return b
}

// ParseResultResponse parses a result-only response payload.
func ParseResultResponse(payload []byte) (ResultResponse, error) {
	var r ResultResponse
	if len(payload) < 4 {
		return r, fmt.Errorf("ads: result response too short: %d < 4", len(payload))
	}
	r.Result = binary.LittleEndian.Uint32(payload)
	return r, nil
}

// RegisterPortRequest is the payload of a CmdRegisterPort request: the AMS
// port the server declares (e.g. cmd/adsserver's -port flag), plus the NetId
// it belongs to (normally the router's own NetId; informational — the
// router ignores it). Port 0 registers the connection as a client instead
// (router R6).
type RegisterPortRequest struct {
	NetId NetId
	Port  uint16
}

// Encode serializes the request payload (8 bytes).
func (r RegisterPortRequest) Encode() []byte {
	b := make([]byte, 8)
	copy(b, r.NetId[:])
	binary.LittleEndian.PutUint16(b[6:8], r.Port)
	return b
}

// ParseRegisterPortRequest parses a CmdRegisterPort request payload.
func ParseRegisterPortRequest(payload []byte) (RegisterPortRequest, error) {
	var r RegisterPortRequest
	if len(payload) < 8 {
		return r, fmt.Errorf("ads: register-port request too short: %d < 8", len(payload))
	}
	copy(r.NetId[:], payload[:6])
	r.Port = binary.LittleEndian.Uint16(payload[6:8])
	return r, nil
}
