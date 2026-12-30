package ads

import (
	"errors"
	"fmt"
)

// Global codes (AdsDef.h: GLOBALERR_*): apply across
// all index groups and operations.
var (
	NoError                 = &Error{Code: 0x0000} // success (ERR_NOERROR)
	ErrInternal             = &Error{Code: 0x0001} // internal/undefined error
	ErrNoRealTime           = &Error{Code: 0x0002} // no real-time connection
	ErrAllocLockedMem       = &Error{Code: 0x0003} // memory allocation locked
	ErrInsertMailbox        = &Error{Code: 0x0004} // mailbox full — ADS message not sent
	ErrWrongReceiveHMsg     = &Error{Code: 0x0005} // wrong HMSG correlation ID
	ErrTargetPortNotFound   = &Error{Code: 0x0006} // ADS server not listening
	ErrMissingRoute         = &Error{Code: 0x0007} // no valid AMS route configured
	ErrUnknownCmdID         = &Error{Code: 0x0008} // unknown or unsupported command
	ErrBadTaskID            = &Error{Code: 0x0009} // invalid task identifier
	ErrNoIO                 = &Error{Code: 0x000A} // no I/O present on device
	ErrUnknownAmsCmd        = &Error{Code: 0x000B} // unsupported AMS command code
	ErrWin32Error           = &Error{Code: 0x000C} // underlying Windows error
	ErrPortNotConnected     = &Error{Code: 0x000D} // TCP port not connected
	ErrInvalidAmsLength     = &Error{Code: 0x000E} // payload length out of range
	ErrInvalidAmsNetId      = &Error{Code: 0x000F} // invalid AMS network ID
	ErrLowInstLevel         = &Error{Code: 0x0010} // TwinCAT installation level too low
	ErrNoDebugAvailable     = &Error{Code: 0x0011} // debugger not available
	ErrPortDisabled         = &Error{Code: 0x0012} // TwinCAT system service disabled
	ErrPortAlreadyConnected = &Error{Code: 0x0013} // TCP port already connected
	ErrAmsSyncWin32Error    = &Error{Code: 0x0014} // AMS sync returned a Win32 error
	ErrAmsSyncTimeout       = &Error{Code: 0x0015} // AMS sync operation timed out
	ErrAmsSyncError         = &Error{Code: 0x0016} // AMS sync reported an error
	ErrAmsSyncNoIndexInMap  = &Error{Code: 0x0017} // no index map for AMS sync
	ErrInvalidAmsPort       = &Error{Code: 0x0018} // invalid AMS port number
	ErrNoMemoryGlobal       = &Error{Code: 0x0019} // out of global memory
	ErrTcpSend              = &Error{Code: 0x001A} // TCP send failure
	ErrHostUnreachable      = &Error{Code: 0x001B} // host is unreachable
	ErrInvalidAmsFragment   = &Error{Code: 0x001C} // invalid AMS fragmentation
	ErrTlsSend              = &Error{Code: 0x001D} // TLS secure connection failed
	ErrAccessDeniedGlobal   = &Error{Code: 0x001E} // secure ADS access denied
)

// Router codes (AdsDef.h: ROUTERERR_*): the router's
// internal operation: mailboxes, memory, ports.
var (
	ErrNoLockedMemory       = &Error{Code: 0x0500} // locked memory cannot be allocated
	ErrResizeMemory         = &Error{Code: 0x0501} // router memory size change failed
	ErrMailboxFull          = &Error{Code: 0x0502} // mailbox at the maximum message count
	ErrDebugBoxFull         = &Error{Code: 0x0503} // debug mailbox full
	ErrUnknownPortType      = &Error{Code: 0x0504} // port type not recognised
	ErrRouterNotInitialized = &Error{Code: 0x0505} // router has not been initialised
	ErrPortAlreadyInUse     = &Error{Code: 0x0506}
	ErrPortNotRegistered    = &Error{Code: 0x0507}
	ErrNoMoreQueues         = &Error{Code: 0x0508}
	ErrInvalidPort          = &Error{Code: 0x0509} // port invalid
	ErrRouterNotActivated   = &Error{Code: 0x050A} // router not activated
	ErrFragmentBoxFull      = &Error{Code: 0x050B} // fragmented-mailbox maximum reached
	ErrFragmentTimeout      = &Error{Code: 0x050C} // fragment timeout occurred
	ErrPortToRemove         = &Error{Code: 0x050D} // port removed
)

// Device codes (AdsDef.h: ADSERR_DEVICE_*): device
// state, symbols, licensing and transaction modes.
var (
	ErrDeviceError           = &Error{Code: 0x0700} // generic device error
	ErrServiceNotSupported   = &Error{Code: 0x0701} // requested service not implemented
	ErrInvalidGroup          = &Error{Code: 0x0702} // index group not supported
	ErrInvalidOffset         = &Error{Code: 0x0703} // index offset invalid
	ErrInvalidAccess         = &Error{Code: 0x0704} // access not permitted at this offset
	ErrInvalidSize           = &Error{Code: 0x0705} // transfer size invalid
	ErrInvalidData           = &Error{Code: 0x0706} // data value invalid or out of range
	ErrDeviceNotReady        = &Error{Code: 0x0707} // device not ready for operation
	ErrDeviceBusy            = &Error{Code: 0x0708} // device currently busy
	ErrInvalidContext        = &Error{Code: 0x0709} // operation in wrong context
	ErrDeviceNoMemory        = &Error{Code: 0x070A} // device local memory exhausted
	ErrDeviceInvalidParam    = &Error{Code: 0x070B} // parameter value invalid
	ErrDeviceNotFound        = &Error{Code: 0x070C} // symbol or object not found
	ErrDeviceSyntax          = &Error{Code: 0x070D} // syntax error in request
	ErrDeviceIncompatible    = &Error{Code: 0x070E} // object incompatible with request
	ErrDeviceExists          = &Error{Code: 0x070F} // symbol/object already exists
	ErrSymbolNotFound        = &Error{Code: 0x0710} // symbol not in table
	ErrSymbolVersionInvalid  = &Error{Code: 0x0711} // symbol version does not match
	ErrDeviceInvalidState    = &Error{Code: 0x0712} // device in invalid state
	ErrTransModeNotSupported = &Error{Code: 0x0713} // transmission mode not supported
	ErrNotifyHandleInvalid   = &Error{Code: 0x0714} // notification handle invalid
	ErrNotifyClientUnknown   = &Error{Code: 0x0715} // client not registered for notifications
	ErrNoMoreHandles         = &Error{Code: 0x0716} // no more notification handles available
	ErrInvalidWatchSize      = &Error{Code: 0x0717} // watch buffer too small for symbol
	ErrDeviceNotInit         = &Error{Code: 0x0718} // device not initialised
	ErrDeviceTimeout         = &Error{Code: 0x0719} // device operation timed out
	ErrNoInterface           = &Error{Code: 0x071A} // requested interface not available
	ErrInvalidInterface      = &Error{Code: 0x071B} // interface identifier invalid
	ErrInvalidClsId          = &Error{Code: 0x071C} // class ID invalid
	ErrInvalidObjId          = &Error{Code: 0x071D} // object ID invalid
	ErrPending               = &Error{Code: 0x071E} // request pending (not an error per se)
	ErrAborted               = &Error{Code: 0x071F} // request aborted
	ErrWarning               = &Error{Code: 0x0720} // non-fatal warning
	ErrInvalidArrayIdx       = &Error{Code: 0x0721} // array index out of bounds
	ErrSymbolNotActive       = &Error{Code: 0x0722} // symbol not active/valid
	ErrAccessDenied          = &Error{Code: 0x0723} // access denied (e.g. read-only)
	ErrLicenseNotFound       = &Error{Code: 0x0724} // license file not found
	ErrLicenseExpired        = &Error{Code: 0x0725} // license has expired
	ErrLicenseExceeded       = &Error{Code: 0x0726} // license usage exceeded limit
	ErrLicenseInvalid        = &Error{Code: 0x0727} // license file invalid/corrupt
	ErrLicenseSystemId       = &Error{Code: 0x0728} // license system ID does not match
	ErrLicenseNoTimeLimit    = &Error{Code: 0x0729} // license has no time limit
	ErrLicenseFutureIssue    = &Error{Code: 0x072A} // license issue time is in the future
	ErrLicenseTimeTooLong    = &Error{Code: 0x072B} // license period exceeds reasonable bounds
	ErrDeviceException       = &Error{Code: 0x072C} // exception occurred during device init
	ErrLicenseDuplicated     = &Error{Code: 0x072D} // license file read/parsed twice
	ErrSignatureInvalid      = &Error{Code: 0x072E} // certificate/signature invalid
	ErrCertificateInvalid    = &Error{Code: 0x072F} // X.509 certificate invalid
	ErrLicenseOemNotFound    = &Error{Code: 0x0730} // OEM public key not recognised
	ErrLicenseRestricted     = &Error{Code: 0x0731} // license not valid for this system ID
	ErrLicenseDemoDenied     = &Error{Code: 0x0732} // demo license usage prohibited
	ErrInvalidFncId          = &Error{Code: 0x0733} // invalid function ID supplied
	ErrOutOfRange            = &Error{Code: 0x0734} // value outside valid range
	ErrInvalidAlignment      = &Error{Code: 0x0735} // data alignment invalid
	ErrLicensePlatform       = &Error{Code: 0x0736} // platform level incompatible
	ErrForwardPl             = &Error{Code: 0x0737} // forward to passive processing level
	ErrForwardDl             = &Error{Code: 0x0738} // forward to dispatch level
	ErrForwardRt             = &Error{Code: 0x0739} // forward to real-time level
)

// Client codes (AdsDef.h: ADSERR_CLIENT_*).
// Client-side: parameters, hashing, sync, ids.
var (
	ErrClientError        = &Error{Code: 0x0740} // general client error
	ErrClientInvalidParam = &Error{Code: 0x0741} // invalid parameter passed to client API
	ErrListEmpty          = &Error{Code: 0x0742} // polling list / subscription empty
	ErrVarUsed            = &Error{Code: 0x0743} // variable already connected/used
	ErrDupInvokeId        = &Error{Code: 0x0744} // duplicate invoke identifier
	ErrSyncTimeout        = &Error{Code: 0x0745} // synchronization timeout exceeded
	ErrW32Error           = &Error{Code: 0x0746} // Windows subsystem error
	ErrTimeoutInvalid     = &Error{Code: 0x0747} // timeout value invalid
	ErrPortNotOpen        = &Error{Code: 0x0748} // ADS port not open/connected
	ErrNoAmsAddress       = &Error{Code: 0x0749} // AMS address not configured
	ErrSyncInternal       = &Error{Code: 0x0750} // internal sync error
	ErrAddHash            = &Error{Code: 0x0751} // key already exists in hash table
	ErrRemoveHash         = &Error{Code: 0x0752} // key not found in hash table
	ErrNoMoreSym          = &Error{Code: 0x0753} // no more symbols in cache
	ErrSyncResInvalid     = &Error{Code: 0x0754} // synchronization result invalid
	ErrSyncPortLocked     = &Error{Code: 0x0755} // sync port currently locked
	ErrRequestCancelled   = &Error{Code: 0x0756} // request was explicitly cancelled
)

// Real-time codes (AdsDef.h: RTERR_*).
// TwinCAT-internal; kept so hooks can report them.
var (
	ErrRtInternal           = &Error{Code: 0x1000} // internal error in the real-time system
	ErrRtBadTimerPeriods    = &Error{Code: 0x1001} // timer value not valid
	ErrRtInvalidTaskPtr     = &Error{Code: 0x1002} // task pointer is 0
	ErrRtInvalidStackPtr    = &Error{Code: 0x1003} // stack pointer is 0
	ErrRtPrioExists         = &Error{Code: 0x1004} // task priority already assigned
	ErrRtNoMoreTCB          = &Error{Code: 0x1005} // no free TCB (max 64)
	ErrRtNoMoreSemaphores   = &Error{Code: 0x1006} // no free semaphores (max 64)
	ErrRtNoMoreQueues       = &Error{Code: 0x1007} // no free queue space (max 64)
	ErrRtExtIrqAlreadyDef   = &Error{Code: 0x100D} // external sync interrupt already applied
	ErrRtExtIrqNotDef       = &Error{Code: 0x100E} // no external sync interrupt applied
	ErrRtExtIrqInstallFail  = &Error{Code: 0x100F} // external sync interrupt install failed
	ErrRtIrqlNotLessOrEqual = &Error{Code: 0x1010} // service called outside valid IRQL
	ErrRtVmxNotSupported    = &Error{Code: 0x1017} // Intel VT-x not supported
	ErrRtVmxDisabled        = &Error{Code: 0x1018} // Intel VT-x disabled in BIOS
	ErrRtVmxControlsMissing = &Error{Code: 0x1019} // Intel VT-x control function missing
	ErrRtVmxEnableFails     = &Error{Code: 0x101A} // Intel VT-x activation failed
)

// codeNames maps ADS return codes to their short names.
var codeNames = map[uint32]string{
	0x0000: "no error",
	0x0001: "internal error",
	0x0002: "no real time",
	0x0003: "allocation locked memory error",
	0x0004: "mailbox full",
	0x0005: "wrong HMSG",
	0x0006: "target port not found",
	0x0007: "missing route",
	0x0008: "unknown command ID",
	0x0009: "invalid task ID",
	0x000A: "no IO",
	0x000B: "unknown AMS command",
	0x000C: "Win32 error",
	0x000D: "port not connected",
	0x000E: "invalid AMS length",
	0x000F: "invalid AMS Net ID",
	0x0010: "installation level too low",
	0x0011: "no debugging available",
	0x0012: "port disabled",
	0x0013: "port already connected",
	0x0014: "AMS sync Win32 error",
	0x0015: "AMS sync timeout",
	0x0016: "AMS sync error",
	0x0017: "no index map for AMS sync",
	0x0018: "invalid AMS port",
	0x0019: "no memory",
	0x001A: "tcp send error",
	0x001B: "host unreachable",
	0x001C: "invalid AMS fragment",
	0x001D: "TLS send error",
	0x001E: "secure ADS access denied",
	0x0500: "locked memory cannot be allocated",
	0x0501: "router memory size could not be changed",
	0x0502: "mailbox full",
	0x0503: "debug mailbox full",
	0x0504: "unknown port type",
	0x0505: "router not initialized",
	0x0506: "port already in use",
	0x0507: "port not registered",
	0x0508: "no more queues",
	0x0509: "invalid port",
	0x050A: "router not activated",
	0x050B: "fragment mailbox full",
	0x050C: "fragment timeout",
	0x050D: "port to be removed",
	0x0700: "device error",
	0x0701: "service not supported",
	0x0702: "invalid index group",
	0x0703: "invalid index offset",
	0x0704: "invalid access",
	0x0705: "invalid size",
	0x0706: "invalid data",
	0x0707: "device not ready",
	0x0708: "device busy",
	0x0709: "invalid context",
	0x070A: "out of memory",
	0x070B: "invalid parameter value",
	0x070C: "not found",
	0x070D: "syntax error",
	0x070E: "objects do not match",
	0x070F: "object already exists",
	0x0710: "symbol not found",
	0x0711: "symbol version invalid",
	0x0712: "invalid device state",
	0x0713: "trans mode not supported",
	0x0714: "notification handle invalid",
	0x0715: "notification client not registered",
	0x0716: "no more notification handles",
	0x0717: "watch size too big",
	0x0718: "device not initialized",
	0x0719: "device timeout",
	0x071A: "query interface failed",
	0x071B: "wrong interface required",
	0x071C: "class id invalid",
	0x071D: "object id invalid",
	0x071E: "request pending",
	0x071F: "request aborted",
	0x0720: "signal warning",
	0x0721: "invalid array index",
	0x0722: "symbol not active",
	0x0723: "access denied",
	0x0724: "license not found",
	0x0725: "license expired",
	0x0726: "license exceeded",
	0x0727: "license invalid",
	0x0728: "license invalid system id",
	0x0729: "license not time limited",
	0x072A: "license issue time in the future",
	0x072B: "license time period too long",
	0x072C: "exception in device specific code",
	0x072D: "license file read twice",
	0x072E: "invalid signature",
	0x072F: "public key certificate invalid",
	0x0730: "public key not known from OEM",
	0x0731: "license not valid for this system id",
	0x0732: "demo license prohibited",
	0x0733: "invalid function id",
	0x0734: "outside the valid range",
	0x0735: "invalid alignment",
	0x0736: "invalid platform level",
	0x0737: "forward to passive level",
	0x0738: "forward to dispatch level",
	0x0739: "forward to real-time",
	0x0740: "client error",
	0x0741: "invalid parameter at service call",
	0x0742: "polling list is empty",
	0x0743: "var connection already in use",
	0x0744: "invoke id in use",
	0x0745: "timeout elapsed",
	0x0746: "error in win32 subsystem",
	0x0747: "invalid client timeout value",
	0x0748: "port not open",
	0x0749: "no ams address",
	0x0750: "internal error in ads sync",
	0x0751: "hash table overflow",
	0x0752: "key not found in hash table",
	0x0753: "no more symbols in cache",
	0x0754: "invalid response received",
	0x0755: "sync port locked",
	0x0756: "request cancelled",
	0x1000: "internal error in the real-time system",
	0x1001: "timer value not valid",
	0x1002: "invalid task pointer",
	0x1003: "invalid stack pointer",
	0x1004: "task priority already assigned",
	0x1005: "no free tcb available",
	0x1006: "no free semaphores available",
	0x1007: "no free queue space available",
	0x100D: "external sync interrupt already applied",
	0x100E: "no external sync interrupt applied",
	0x100F: "external sync interrupt install failed",
	0x1010: "service called in the wrong context",
	0x1017: "intel vt-x not supported",
	0x1018: "intel vt-x disabled in the bios",
	0x1019: "intel vt-x function missing",
	0x101A: "intel vt-x activation failed",
}

// codeName returns the short name of an ADS code.
// Unknown codes format as "unknown error 0x...".
func codeName(code uint32) string {
	if name, ok := codeNames[code]; ok {
		return name
	}
	return fmt.Sprintf("unknown error 0x%04X", code)
}

// Connection-state sentinels: plain errors.Is targets,
// not AMS return codes.
var (
	// ErrClosed: every operation errors once Close ran.
	ErrClosed = errors.New("ads: closed")

	// ErrNotConnected: device operations fail until a
	// target is bound; router-local ops still work.
	ErrNotConnected = errors.New("ads: not connected")
)
