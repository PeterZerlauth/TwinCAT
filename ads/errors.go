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
	name, ok := codeNames[e.Code]
	if !ok {
		name = fmt.Sprintf("unknown error 0x%04X", e.Code)
	}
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

// Global codes (AdsDef.h: GLOBALERR_*).
var (
	ErrTargetPortNotFound = &Error{Code: 0x0006} // ADS server not started
	ErrMissingRoute       = &Error{Code: 0x0007} // no route to target machine
	ErrNoMemoryGlobal     = &Error{Code: 0x0019}
	ErrTcpSend            = &Error{Code: 0x001A}
)

// Router codes (AdsDef.h: ROUTERERR_*).
var (
	ErrPortAlreadyInUse  = &Error{Code: 0x0506}
	ErrPortNotRegistered = &Error{Code: 0x0507}
	ErrNoMoreQueues      = &Error{Code: 0x0508}
)

// Device codes (AdsDef.h: ADSERR_DEVICE_*).
var (
	ErrDeviceError           = &Error{Code: 0x0700}
	ErrServiceNotSupported   = &Error{Code: 0x0701}
	ErrInvalidGroup          = &Error{Code: 0x0702}
	ErrInvalidOffset         = &Error{Code: 0x0703}
	ErrInvalidAccess         = &Error{Code: 0x0704}
	ErrInvalidSize           = &Error{Code: 0x0705}
	ErrInvalidData           = &Error{Code: 0x0706}
	ErrDeviceNotReady        = &Error{Code: 0x0707}
	ErrDeviceBusy            = &Error{Code: 0x0708}
	ErrInvalidContext        = &Error{Code: 0x0709}
	ErrDeviceNoMemory        = &Error{Code: 0x070A}
	ErrDeviceInvalidParam    = &Error{Code: 0x070B}
	ErrDeviceNotFound        = &Error{Code: 0x070C}
	ErrDeviceSyntax          = &Error{Code: 0x070D}
	ErrDeviceIncompatible    = &Error{Code: 0x070E}
	ErrDeviceExists          = &Error{Code: 0x070F}
	ErrSymbolNotFound        = &Error{Code: 0x0710}
	ErrSymbolVersionInvalid  = &Error{Code: 0x0711}
	ErrDeviceInvalidState    = &Error{Code: 0x0712}
	ErrTransModeNotSupported = &Error{Code: 0x0713}
	ErrNotifyHandleInvalid   = &Error{Code: 0x0714}
	ErrNotifyClientUnknown   = &Error{Code: 0x0715}
	ErrNoMoreHandles         = &Error{Code: 0x0716}
	ErrInvalidWatchSize      = &Error{Code: 0x0717}
	ErrDeviceNotInit         = &Error{Code: 0x0718}
	ErrDeviceTimeout         = &Error{Code: 0x0719}
	ErrNoInterface           = &Error{Code: 0x071A}
	ErrInvalidInterface      = &Error{Code: 0x071B}
	ErrInvalidClsId          = &Error{Code: 0x071C}
	ErrInvalidObjId          = &Error{Code: 0x071D}
	ErrPending               = &Error{Code: 0x071E}
	ErrAborted               = &Error{Code: 0x071F}
	ErrWarning               = &Error{Code: 0x0720}
	ErrInvalidArrayIdx       = &Error{Code: 0x0721}
	ErrSymbolNotActive       = &Error{Code: 0x0722}
	ErrAccessDenied          = &Error{Code: 0x0723}
)

// Client codes (AdsDef.h: ADSERR_CLIENT_*).
var (
	ErrClientError        = &Error{Code: 0x0740}
	ErrClientInvalidParam = &Error{Code: 0x0741}
	ErrListEmpty          = &Error{Code: 0x0742}
	ErrVarUsed            = &Error{Code: 0x0743}
	ErrDupInvokeId        = &Error{Code: 0x0744}
	ErrSyncTimeout        = &Error{Code: 0x0745}
	ErrW32Error           = &Error{Code: 0x0746}
	ErrTimeoutInvalid     = &Error{Code: 0x0747}
	ErrPortNotOpen        = &Error{Code: 0x0748}
	ErrNoAmsAddr          = &Error{Code: 0x0749}
	ErrSyncInternal       = &Error{Code: 0x0750}
	ErrAddHash            = &Error{Code: 0x0751}
	ErrRemoveHash         = &Error{Code: 0x0752}
	ErrNoMoreSym          = &Error{Code: 0x0753}
	ErrSyncResInvalid     = &Error{Code: 0x0754}
	ErrSyncPortLocked     = &Error{Code: 0x0755}
)

// codeNames maps every documented ADS return code to a short name, used for
// error messages. Values mirror AdsDef.h.
var codeNames = map[uint32]string{
	0x0006: "target port not found",
	0x0007: "missing route",
	0x0019: "no memory",
	0x001A: "tcp send error",

	0x0506: "port already in use",
	0x0507: "port not registered",
	0x0508: "no more queues",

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
}
