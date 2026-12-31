// Package server implements an ADS server device.
// A symbol table serves READ/WRITE/state requests.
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
	"github.com/PeterZerlauth/TwinCAT/logging"
	"log/slog"
)

// maxStates is the exclusive bound for valid states.
// The C++ client throws for values >= 20.
const maxStates = 20

// State is the device state pair, both ADSSTATE codes.
// DevState 0 matches the FakeTarget reference.
type State struct {
	AdsState uint16
	DevState uint16
}

// Server is a named ADS device with a symbol table.
// It starts in CONFIG; registration flips it to RUN.
type Server struct {
	name string
	port uint16 // AMS port to register (set at construction; Register uses it)
	// log is this server's own protocol logger, off by
	// default; assigned once in NewServer, never nil.
	log   *logging.Logger
	mu    sync.Mutex
	table *SymbolTable
	state State
	// restartCounter is the 4-bit restart generation
	// reported in index group 240; never reports 0.
	restartCounter uint8
	netId          ads.NetId // router's NetId, set at registration (S5)

	// files is the file service backing store.
	// A host-dir jail, off until SetFileRoot.
	files *FileStore

	// registry and rtime are the synthetic registry and
	// RTime backends (see registry.go, rtime.go).
	registry *registryStore
	rtime    *rtimeService

	// procsEnabled gates process spawning (group 500);
	// numProcs records the last SETNUMPROC (1200) value.
	procsEnabled bool
	numProcs     uint32

	// Lifecycle: startMu guards stopped and routerConn.
	startMu    sync.Mutex
	stopped    bool     // Stop was requested; consumed at Start entry
	routerConn net.Conn // Start's router conn; nil when not serving

	// Handler hooks: a non-nil hook fully takes over the
	// matching command. Set before Start; no locks held.
	OnRead      func(indexGroup, indexOffset uint, length int) (data []byte, err error)
	OnWrite     func(indexGroup, indexOffset uint, data []byte) error
	OnReadWrite func(indexGroup, indexOffset uint, readSize int, writeData []byte) (data []byte, err error)

	// Symbolic hooks serve value-by-name requests only;
	// other name-based groups keep built-in shapes.
	OnReadBySymbol      func(name string, length int) (data []byte, err error)
	OnWriteBySymbol     func(name string, data []byte) error
	OnReadWriteBySymbol func(name string, readSize int, writeData []byte) (data []byte, err error)

	// rpcMu guards rpcMethods, keyed by symbol path and
	// method name (rpc.go).
	rpcMu      sync.Mutex
	rpcMethods map[rpcKey]*rpcMethod

	// notifyMu guards the notification registry.
	// connW is nil until Serve registers it.
	notifyMu      sync.Mutex
	notifies      map[uint32]*notification // hNotify → notification
	nextNotify    uint32                   // last hNotify allocated (0 = none yet)
	connW         *connWriter              // set by Serve, guarded by notifyMu
	pushInvokeID  atomic.Uint32            // invoke ids for pushes (never 0)
	onchaWatchers atomic.Int32             // ONCHA count; notifyChanged fast path

	// rawOnchaWatchers counts the event-driven ONCHA
	// watches on raw index groups; notifyRawChanged
	// uses it as its fast path.
	rawOnchaWatchers atomic.Int32
}

// NewServer creates a server in state CONFIG.
// It registers the given port with the router.
func NewServer(name string, port uint16) *Server {
	return &Server{
		name:           name,
		port:           port,
		log:            logging.New(),
		table:          NewSymbolTable(),
		state:          State{AdsState: ads.StateConfig, DevState: 0},
		restartCounter: 1, // initial start done; the counter never reports 0
		files:          newFileStore(),
		registry:       newRegistryStore(),
		rtime:          newRTimeService(),
		notifies:       make(map[uint32]*notification),
		rpcMethods:     make(map[rpcKey]*rpcMethod),
	}
}

// Logging sets the protocol log level; only levels
// below Info (Debug) print. Off by default.
func (s *Server) Logging(level slog.Level) { s.log.SetLevel(level) }

// Name returns the name reported by READDEVICEINFO.
func (s *Server) Name() string { return s.name }

// Table returns the server's symbol table.
func (s *Server) Table() *SymbolTable { return s.table }

// AddSymbol adds a writable symbol to the table. A
// []byte value is the raw wire image; else it encodes
// via the data type.
func (s *Server) AddSymbol(name string, dataType uint32, value any) error {
	_, err := s.table.Add(name, dataType, value, true)
	return err
}

// AddSymbolWithTypeName adds a writable symbol.
// An explicit PLC type name; empty derives it.
func (s *Server) AddSymbolWithTypeName(name string, dataType uint32, typeName string, value any) error {
	_, err := s.table.AddWithTypeName(name, dataType, typeName, value, true)
	return err
}

// AddReadOnlySymbol adds a write-protected symbol.
func (s *Server) AddReadOnlySymbol(name string, dataType uint32, value any) error {
	_, err := s.table.Add(name, dataType, value, false)
	return err
}

// Symbols returns a snapshot of the symbol table.
// Values are copies.
func (s *Server) Symbols() map[string]Symbol {
	return s.table.Symbols()
}

// State returns a copy of the current device state.
func (s *Server) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// SetState validates and stores a new state.
// Both values must be < maxStates; no other checks.
func (s *Server) SetState(adsState, devState uint16) error {
	if adsState >= maxStates || devState >= maxStates {
		return &ads.Error{Code: ads.ErrDeviceInvalidParam.Code, Op: "set state"}
	}
	s.mu.Lock()
	s.state = State{AdsState: adsState, DevState: devState}
	s.mu.Unlock()
	return nil
}

// Reconfig restarts the device: counter bumps, state
// returns to CONFIG. devState must be < maxStates.
func (s *Server) Reconfig(devState uint16) error {
	if devState >= maxStates {
		return &ads.Error{Code: ads.ErrDeviceInvalidParam.Code, Op: "reconfig"}
	}
	s.mu.Lock()
	// The counter is 4 bits: cycle 1..15 so it
	// never reports 0.
	s.restartCounter = s.restartCounter%15 + 1
	s.state = State{AdsState: ads.StateConfig, DevState: devState}
	s.mu.Unlock()
	return nil
}

// SetFileRoot enables the file service rooted at dir.
// Call before Start/Serve; paths are jailed to dir.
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
	// Resolve the root's symlinks once: the baseline
	// for jail-escape checks (checkSymlinks).
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("server: SetFileRoot: %w", err)
	}
	s.files.mu.Lock()
	defer s.files.mu.Unlock()
	s.files.root = abs
	s.files.rootReal = realPath
	return nil
}

// markRegistered flips CONFIG to RUN after router
// registration succeeds. DevState is preserved.
func (s *Server) markRegistered() {
	s.mu.Lock()
	if s.state.AdsState == ads.StateConfig {
		s.state.AdsState = ads.StateRun
	}
	s.mu.Unlock()
}
