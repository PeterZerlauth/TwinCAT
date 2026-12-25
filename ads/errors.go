package ads

import (
	"errors"
	"fmt"
)

// Error is an ADS protocol error: it wraps the ADS return code carried in
// AoEHeader.errorCode (or returned by the C API) plus the operation that
// failed, for context.
type Error struct {
	Code uint32 // ADS return code
	Op   string // which operation failed, e.g. "read"
}

// Error implements the error interface.
func (e *Error) Error() string {
	name := codeName(e.Code)
	if e.Op != "" {
		return fmt.Sprintf("ads: %s: %s (0x%04X)", e.Op, name, e.Code)
	}
	return fmt.Sprintf("ads: %s (0x%04X)", name, e.Code)
}

// Is matches by ADS code, so errors.Is(err, ErrSymbolNotFound) works for any
// *Error carrying that code regardless of its Op.
func (e *Error) Is(target error) bool {
	var t *Error
	if !errors.As(target, &t) {
		return false
	}
	return e.Code == t.Code
}

// Check converts an ADS return code into an error: nil for 0 (no error),
// otherwise an *Error describing the code.
func Check(code uint32, op string) error {
	if code == 0 {
		return nil
	}
	return &Error{Code: code, Op: op}
}

// Global codes (AdsDef.h: GLOBALERR_*). The full table mirrors the
// Beckhoff "ADS Return Codes" page (infosys.beckhoff.com, TF6250
// documentation); Go names follow the package's Err* convention, except
// NoError — the success code 0x0000, which hooks may return in place of
// nil (Check still maps 0 to nil; there is no Err-prefixed alias).
//
// Errors in this group are ADS global error codes that apply across all
// index groups and operations. Hook code can return any of these in place
// of nil to signal a generic failure.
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

// Router codes (AdsDef.h: ROUTERERR_*).
// These errors pertain to the ADS router's internal operation — mailboxes,
// memory management, debug channels, and port lifecycle.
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

// Device codes (AdsDef.h: ADSERR_DEVICE_*).
// These errors originate from the TwinCAT device/server layer and cover
// device state, symbol access, licensing, and transaction modes.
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
// These errors are specific to client-side operations — parameter validation,
// hash table management, synchronization, and invoke identity.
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
	ErrNoAmsAddr          = &Error{Code: 0x0749} // AMS address not configured
	ErrSyncInternal       = &Error{Code: 0x0750} // internal sync error
	ErrAddHash            = &Error{Code: 0x0751} // key already exists in hash table
	ErrRemoveHash         = &Error{Code: 0x0752} // key not found in hash table
	ErrNoMoreSym          = &Error{Code: 0x0753} // no more symbols in cache
	ErrSyncResInvalid     = &Error{Code: 0x0754} // synchronization result invalid
	ErrSyncPortLocked     = &Error{Code: 0x0755} // sync port currently locked
	ErrRequestCancelled   = &Error{Code: 0x0756} // request was explicitly cancelled
)

// Real-time codes (AdsDef.h: RTERR_*). TwinCAT-internal: a Go server
// never produces these, but the catalog stays complete so hook code can
// report any documented ADS return code and Error() can name them.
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

// codeName returns the short name of an ADS return code, used for error
// messages. Values mirror AdsDef.h and the Beckhoff "ADS Return Codes"
// table; unknown codes format as "unknown error 0x...".
func codeName(code uint32) string {
	switch code {
	case 0x0000:
		return "no error"
	case 0x0001:
		return "internal error"
	case 0x0002:
		return "no real time"
	case 0x0003:
		return "allocation locked memory error"
	case 0x0004:
		return "mailbox full"
	case 0x0005:
		return "wrong HMSG"
	case 0x0006:
		return "target port not found"
	case 0x0007:
		return "missing route"
	case 0x0008:
		return "unknown command ID"
	case 0x0009:
		return "invalid task ID"
	case 0x000A:
		return "no IO"
	case 0x000B:
		return "unknown AMS command"
	case 0x000C:
		return "Win32 error"
	case 0x000D:
		return "port not connected"
	case 0x000E:
		return "invalid AMS length"
	case 0x000F:
		return "invalid AMS Net ID"
	case 0x0010:
		return "installation level too low"
	case 0x0011:
		return "no debugging available"
	case 0x0012:
		return "port disabled"
	case 0x0013:
		return "port already connected"
	case 0x0014:
		return "AMS sync Win32 error"
	case 0x0015:
		return "AMS sync timeout"
	case 0x0016:
		return "AMS sync error"
	case 0x0017:
		return "no index map for AMS sync"
	case 0x0018:
		return "invalid AMS port"
	case 0x0019:
		return "no memory"
	case 0x001A:
		return "tcp send error"
	case 0x001B:
		return "host unreachable"
	case 0x001C:
		return "invalid AMS fragment"
	case 0x001D:
		return "TLS send error"
	case 0x001E:
		return "secure ADS access denied"

	case 0x0500:
		return "locked memory cannot be allocated"
	case 0x0501:
		return "router memory size could not be changed"
	case 0x0502:
		return "mailbox full"
	case 0x0503:
		return "debug mailbox full"
	case 0x0504:
		return "unknown port type"
	case 0x0505:
		return "router not initialized"
	case 0x0506:
		return "port already in use"
	case 0x0507:
		return "port not registered"
	case 0x0508:
		return "no more queues"
	case 0x0509:
		return "invalid port"
	case 0x050A:
		return "router not activated"
	case 0x050B:
		return "fragment mailbox full"
	case 0x050C:
		return "fragment timeout"
	case 0x050D:
		return "port to be removed"

	case 0x0700:
		return "device error"
	case 0x0701:
		return "service not supported"
	case 0x0702:
		return "invalid index group"
	case 0x0703:
		return "invalid index offset"
	case 0x0704:
		return "invalid access"
	case 0x0705:
		return "invalid size"
	case 0x0706:
		return "invalid data"
	case 0x0707:
		return "device not ready"
	case 0x0708:
		return "device busy"
	case 0x0709:
		return "invalid context"
	case 0x070A:
		return "out of memory"
	case 0x070B:
		return "invalid parameter value"
	case 0x070C:
		return "not found"
	case 0x070D:
		return "syntax error"
	case 0x070E:
		return "objects do not match"
	case 0x070F:
		return "object already exists"
	case 0x0710:
		return "symbol not found"
	case 0x0711:
		return "symbol version invalid"
	case 0x0712:
		return "invalid device state"
	case 0x0713:
		return "trans mode not supported"
	case 0x0714:
		return "notification handle invalid"
	case 0x0715:
		return "notification client not registered"
	case 0x0716:
		return "no more notification handles"
	case 0x0717:
		return "watch size too big"
	case 0x0718:
		return "device not initialized"
	case 0x0719:
		return "device timeout"
	case 0x071A:
		return "query interface failed"
	case 0x071B:
		return "wrong interface required"
	case 0x071C:
		return "class id invalid"
	case 0x071D:
		return "object id invalid"
	case 0x071E:
		return "request pending"
	case 0x071F:
		return "request aborted"
	case 0x0720:
		return "signal warning"
	case 0x0721:
		return "invalid array index"
	case 0x0722:
		return "symbol not active"
	case 0x0723:
		return "access denied"
	case 0x0724:
		return "license not found"
	case 0x0725:
		return "license expired"
	case 0x0726:
		return "license exceeded"
	case 0x0727:
		return "license invalid"
	case 0x0728:
		return "license invalid system id"
	case 0x0729:
		return "license not time limited"
	case 0x072A:
		return "license issue time in the future"
	case 0x072B:
		return "license time period too long"
	case 0x072C:
		return "exception in device specific code"
	case 0x072D:
		return "license file read twice"
	case 0x072E:
		return "invalid signature"
	case 0x072F:
		return "public key certificate invalid"
	case 0x0730:
		return "public key not known from OEM"
	case 0x0731:
		return "license not valid for this system id"
	case 0x0732:
		return "demo license prohibited"
	case 0x0733:
		return "invalid function id"
	case 0x0734:
		return "outside the valid range"
	case 0x0735:
		return "invalid alignment"
	case 0x0736:
		return "invalid platform level"
	case 0x0737:
		return "forward to passive level"
	case 0x0738:
		return "forward to dispatch level"
	case 0x0739:
		return "forward to real-time"

	case 0x0740:
		return "client error"
	case 0x0741:
		return "invalid parameter at service call"
	case 0x0742:
		return "polling list is empty"
	case 0x0743:
		return "var connection already in use"
	case 0x0744:
		return "invoke id in use"
	case 0x0745:
		return "timeout elapsed"
	case 0x0746:
		return "error in win32 subsystem"
	case 0x0747:
		return "invalid client timeout value"
	case 0x0748:
		return "port not open"
	case 0x0749:
		return "no ams address"
	case 0x0750:
		return "internal error in ads sync"
	case 0x0751:
		return "hash table overflow"
	case 0x0752:
		return "key not found in hash table"
	case 0x0753:
		return "no more symbols in cache"
	case 0x0754:
		return "invalid response received"
	case 0x0755:
		return "sync port locked"
	case 0x0756:
		return "request cancelled"

	case 0x1000:
		return "internal error in the real-time system"
	case 0x1001:
		return "timer value not valid"
	case 0x1002:
		return "invalid task pointer"
	case 0x1003:
		return "invalid stack pointer"
	case 0x1004:
		return "task priority already assigned"
	case 0x1005:
		return "no free tcb available"
	case 0x1006:
		return "no free semaphores available"
	case 0x1007:
		return "no free queue space available"
	case 0x100D:
		return "external sync interrupt already applied"
	case 0x100E:
		return "no external sync interrupt applied"
	case 0x100F:
		return "external sync interrupt install failed"
	case 0x1010:
		return "service called in the wrong context"
	case 0x1017:
		return "intel vt-x not supported"
	case 0x1018:
		return "intel vt-x disabled in the bios"
	case 0x1019:
		return "intel vt-x function missing"
	case 0x101A:
		return "intel vt-x activation failed"

	default:
		return fmt.Sprintf("unknown error 0x%04X", code)
	}
}

// Connection-state sentinels. These are plain errors.Is targets, not AMS
// return codes: a component reports them when its connection is gone or no
// target device is bound yet.
var (
	// ErrClosed is returned by every operation once Close has been called.
	ErrClosed = errors.New("ads: closed")

	// ErrNotConnected is returned by every device operation (read, write,
	// state, notifications, …) until a target device has been bound.
	// Router-local operations (open/close port, local address) work
	// without a bound target.
	ErrNotConnected = errors.New("ads: not connected")
)
