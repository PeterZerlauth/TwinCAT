// Package server implements an ADS server: a named device with an
// in-memory symbol table that registers a config-declared port with a
// router and answers READ/WRITE/state/device-info requests. The wire
// format and error codes come from the ads package; the protocol contract
// is grounded in the vendored C++ reference (third_party/ADS/) and the official
// Beckhoff documentation — see server/roadmap.md.
//
// Design rules (roadmap): flat code, no closures, state guarded by one
// mutex per component, stdlib only.
package server

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// maxStates is the exclusive upper bound for valid state values: the C++
// client's GetState throws std::out_of_range for anything >= 20
// (ADSSTATE_MAXSTATES; AdsDevice.cpp:123), so the server must never emit
// one.
const maxStates = 20

// State is the device state pair reported by READSTATE and set by
// WRITECONTROL. Both values are ADSSTATE codes (ads/cmd.go); the vendored
// reference has no separate DEVSTATE enum — the client types both states
// as ADSSTATE (AdsDevice.h:32). DevState 0 matches FakeTarget, the only
// server-side reference (AdsLibUnitTest/main.cpp:1442).
type State struct {
	AdsState uint16
	DevState uint16
}

// Server is the server core: a named device, a symbol table and a state.
// It starts in CONFIG; a successful router registration flips it to RUN
// (roadmap S1/S5 decision, 2026-12-21). Frame handling (S3) and
// registration (S5) build on this type.
type Server struct {
	name  string
	port  uint16 // AMS port to register (set at construction; Register uses it)
	mu    sync.Mutex
	table *SymbolTable
	state State
	// restartCounter is the 4-bit restart generation reported in the
	// SYSTEMSERVICE_SYSSERV_STATE index group (240): it increments on each
	// Reconfig and never reports 0. Guarded by mu, like state. See
	// sysserv.go.
	restartCounter uint8
	netId          ads.NetId // router's NetId, set at registration (S5)

	// files is the file service backing store (the SYSTEMSERVICE_F* index
	// groups 120-123/131-133, adsfile.go): a host-directory jail, disabled
	// until SetFileRoot names a root. It carries its own mutex and never
	// takes s.mu.
	files *FileStore

	// procsEnabled gates SYSTEMSERVICE_STARTPROCESS (500, startprocess.go):
	// spawning host processes is a side effect the server owner opts into
	// (SetProcessSpawning / adsserver -enableproc); disabled answers
	// ErrServiceNotSupported. numProcs records the last SETNUMPROC (1200)
	// value — the Go server has no RT cores to partition, so the group
	// stores instead of applying. Both are guarded by mu; see
	// startprocess.go.
	procsEnabled bool
	numProcs     uint32

	// Lifecycle state (roadmap S7): startMu guards stopped and
	// routerConn, the conn Start established and Stop closes. See
	// lifecycle.go.
	startMu    sync.Mutex
	stopped    bool     // Stop was requested; consumed at Start entry
	routerConn net.Conn // Start's router conn; nil when not serving

	// Handler override hooks (roadmap.md user suggestion, 2026-12-22).
	// A non-nil hook fully takes over the matching command: OnRead serves
	// all of CmdRead, OnWrite all of CmdWrite, OnReadWrite all of
	// CmdReadWrite — the built-in index-group dispatch runs only while
	// the hook is nil. indexGroup / indexOffset are the request's index
	// group and offset; length / readSize is how many bytes the client
	// asked to read; writeData is the READ_WRITE write buffer.
	//
	// The hook returns the bytes to answer with — clamped to the
	// requested size, like every built-in path — plus an ADS error code:
	// nil or ads.NoError means success; any other error's code is
	// written back to the client (use the ads sentinels, e.g.
	// ads.ErrSymbolNotFound, or any *ads.Error). A hook that wants to
	// keep built-in behaviour for some index groups serves them itself
	// through s.Table() — the escape hatch for handle-based groups.
	//
	// These raw hooks see the index group and offset only — not the symbol
	// name the name-based index groups carry after the request header.
	// Value-by-name access (IGrpSymValByName 0xF004) is served by the
	// separate OnReadBySymbol/OnWriteBySymbol/OnReadWriteBySymbol hooks
	// below, which receive the symbol name.
	//
	// Set the hooks before Start/Serve, like the symbol table; changing
	// one while the server serves is a data race. Hooks run without
	// holding any server lock: symbol-table access (s.Table()) is safe
	// from one, but never call HandleFrame/Start/Stop from a hook. Value
	// writes done through s.Table() from a hook bypass the built-in
	// write path's ONCHA notification triggers.
	OnRead      func(indexGroup, indexOffset uint, length int) (data []byte, err error)
	OnWrite     func(indexGroup, indexOffset uint, data []byte) error
	OnReadWrite func(indexGroup, indexOffset uint, readSize int, writeData []byte) (data []byte, err error)

	// Symbolic (by-name) hooks: the OnReadBySymbol/OnWriteBySymbol/
	// OnReadWriteBySymbol family. They serve value-by-name requests
	// (IGrpSymValByName) only: the dispatch extracts the symbol name from
	// the request and hands it here, so an application can serve symbol
	// values through s.Table(). Other name-based groups (name→handle,
	// symbol info, version) keep their built-in shapes. When a
	// value-by-name request arrives and the matching BySymbol hook is
	// set, it takes over that request; otherwise the built-in path serves
	// it (the raw hooks above only see non-name index groups). Same set-
	// before-Start/Serve, no-lock, and ONCHA rules as the raw hooks.
	OnReadBySymbol      func(name string, length int) (data []byte, err error)
	OnWriteBySymbol     func(name string, data []byte) error
	OnReadWriteBySymbol func(name string, readSize int, writeData []byte) (data []byte, err error)

	// RPC method registry (phase 3, rpc.go). rpcMu guards rpcMethods,
	// keyed by symbol path and method name; registerRpcMethod populates it
	// before the server serves, and the 0xF00D/0xF00E handlers read it.
	rpcMu      sync.Mutex
	rpcMethods map[rpcKey]*rpcMethod

	// Device-notification state (phase 2, roadmap S3). notifyMu guards
	// the notification registry, connW and nextNotify. connW is the
	// router connection Serve registered and is nil until Serve runs —
	// an in-process server (router handler path) has no conn and rejects
	// ADD with ErrNotifyClientUnknown. Lock order: notifyMu → table.mu,
	// and connW.mu only after both are released (never held across state
	// changes). See notification.go.
	notifyMu     sync.Mutex
	notifies     map[uint32]*notification // hNotify → notification
	nextNotify   uint32                   // last hNotify allocated (0 = none yet)
	connW        *connWriter              // set by Serve, guarded by notifyMu
	pushInvokeID atomic.Uint32            // invoke ids for pushes (never 0)
}

// NewServer creates a server named name that registers port with the
// router (Start/Register), with an empty symbol table, in state CONFIG
// (adsState 15, devState 0). port must be a server port outside the
// router-allocated client pool (30000–30127); Register rejects 0.
func NewServer(name string, port uint16) *Server {
	return &Server{
		name:           name,
		port:           port,
		table:          NewSymbolTable(),
		state:          State{AdsState: ads.StateConfig, DevState: 0},
		restartCounter: 1, // initial start done; the counter never reports 0
		files:          newFileStore(),
		notifies:       make(map[uint32]*notification),
		rpcMethods:     make(map[rpcKey]*rpcMethod),
	}
}

// Name returns the device name reported by READDEVICEINFO.
func (s *Server) Name() string { return s.name }

// Table returns the server's symbol table.
func (s *Server) Table() *SymbolTable { return s.table }

// AddSymbol adds a writable symbol to the server's table — the convenience
// entry point for server owners (cmd/adsserver's sample table, tests):
// Table().Add with writable set. Add's errors (empty or duplicate name,
// unsupported data type, wrong value size) are returned unchanged.
func (s *Server) AddSymbol(name string, dataType uint32, value []byte) error {
	_, err := s.table.Add(name, dataType, value, true)
	return err
}

// AddSymbolWithTypeName adds a writable symbol with an explicit user-defined
// PLC type name for the wire — e.g. an enum-typed variable whose base type
// is DINT but whose type name is "E_Gear", exactly like a real TwinCAT
// target reports. An empty typeName derives the wire name from dataType.
// Same errors as AddSymbol.
func (s *Server) AddSymbolWithTypeName(name string, dataType uint32, typeName string, value []byte) error {
	_, err := s.table.AddWithTypeName(name, dataType, typeName, value, true)
	return err
}

// AddReadOnlySymbol adds a symbol that rejects WRITE / WRITE_CONTROL with
// ADSERR_DEVICE_ACCESS_DENIED, like a const or readonly PLC variable. Same
// errors as AddSymbol.
func (s *Server) AddReadOnlySymbol(name string, dataType uint32, value []byte) error {
	_, err := s.table.Add(name, dataType, value, false)
	return err
}

// Symbols returns a snapshot of the symbol table keyed by symbol name. The
// values are copies — mutating them never touches table state.
func (s *Server) Symbols() map[string]Symbol {
	return s.table.Symbols()
}

// State returns a copy of the current device state.
func (s *Server) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// SetState validates and stores a new state. Both values must be < 20
// (maxStates); otherwise an *ads.Error(ErrDeviceInvalidParam) is returned.
// No transition validation: any state < 20 is accepted (roadmap S1
// decision — the full TwinCAT state machine is out of scope and can be
// added later without breaking clients).
func (s *Server) SetState(adsState, devState uint16) error {
	if adsState >= maxStates || devState >= maxStates {
		return &ads.Error{Code: ads.ErrDeviceInvalidParam.Code, Op: "set state"}
	}
	s.mu.Lock()
	s.state = State{AdsState: adsState, DevState: devState}
	s.mu.Unlock()
	return nil
}

// Reconfig performs an ADS RECONFIG: the device "restarts" — the restart
// counter reported in the SYSTEMSERVICE_SYSSERV_STATE index group (240)
// increments and the device lands back in CONFIG. This is what the C++
// client's SysServAccess::Reconfig drives with WRITE_CONTROL(
// ADSSTATE_RECONFIG): it polls the state group until the counter changes
// and the state is CONFIG, so the server must apply both effects
// atomically. devState must be < 20 (maxStates), like SetState. See
// sysserv.go.
func (s *Server) Reconfig(devState uint16) error {
	if devState >= maxStates {
		return &ads.Error{Code: ads.ErrDeviceInvalidParam.Code, Op: "reconfig"}
	}
	s.mu.Lock()
	// The counter is 4 bits (flags bits 8..11): cycle 1..15 so it never
	// reports 0 (the reference's restartCounter is "never 0 if
	// supported").
	s.restartCounter = s.restartCounter%15 + 1
	s.state = State{AdsState: ads.StateConfig, DevState: devState}
	s.mu.Unlock()
	return nil
}

// SetFileRoot enables the server's file service — the SYSTEMSERVICE_F*
// index groups (FOPEN/FCLOSE/FREAD/FWRITE/FDELETE/FRENAME/FFILEFIND,
// adsfile.go) — rooted at dir, which must be an existing directory.
// Client paths resolve inside dir: Windows backslashes become slashes, a
// leading slash is stripped, and anything escaping the root — lexically
// or through a symlink (the root's own symlinks are resolved once here,
// and every request path is re-checked against the real root) — is
// rejected with ErrDeviceInvalidParam. Without a file root the file groups
// answer ErrServiceNotSupported, so the service stays off unless asked
// for (exposing a host directory is the operator's decision —
// cmd/adsserver's -filedir). Call before Start/Serve, like the symbol
// table; changing the root while the server serves races the open-handle
// table.
func (s *Server) SetFileRoot(dir string) error {
	if dir == "" {
		return errors.New("server: SetFileRoot: empty dir")
	}
	st, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("server: SetFileRoot: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("server: SetFileRoot: %s is not a directory", dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("server: SetFileRoot: %w", err)
	}
	// The containment baseline is the root with symlinks resolved, so a
	// jail reached through a symlinked path still compares correctly
	// (adsfile.go checkSymlinks).
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("server: SetFileRoot: %w", err)
	}
	s.files.mu.Lock()
	defer s.files.mu.Unlock()
	s.files.root = abs
	s.files.rootReal = real
	return nil
}

// markRegistered flips the state CONFIG → RUN after a successful router
// registration (roadmap S1/S5 decision: "initial in CONFIG, RUN once
// connected to the router"). DevState is preserved.
func (s *Server) markRegistered() {
	s.mu.Lock()
	if s.state.AdsState == ads.StateConfig {
		s.state.AdsState = ads.StateRun
	}
	s.mu.Unlock()
}
