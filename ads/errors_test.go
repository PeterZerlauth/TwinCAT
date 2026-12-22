package ads

import (
	"errors"
	"strings"
	"testing"
)

func TestErrorIs(t *testing.T) {
	err := &Error{Code: 0x0710, Op: "read"}
	if !errors.Is(err, ErrSymbolNotFound) {
		t.Errorf("errors.Is(0x0710, ErrSymbolNotFound) = false")
	}
	if errors.Is(err, ErrDeviceBusy) {
		t.Errorf("errors.Is(0x0710, ErrDeviceBusy) = true")
	}
	// Same code, different Op still matches.
	err2 := &Error{Code: 0x0710, Op: "write"}
	if !errors.Is(err2, ErrSymbolNotFound) {
		t.Errorf("errors.Is by code across ops = false")
	}
	// Unrelated sentinel error does not match.
	if errors.Is(err, ErrInvalidNetId) {
		t.Errorf("errors.Is(*Error, ErrInvalidNetId) = true")
	}
}

func TestErrorString(t *testing.T) {
	err := &Error{Code: 0x0710, Op: "read"}
	want := "ads: read: symbol not found (0x0710)"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	bare := &Error{Code: 0x0710}
	if got := bare.Error(); got != "ads: symbol not found (0x0710)" {
		t.Errorf("Error() without op = %q", got)
	}

	unknown := &Error{Code: 0x1234, Op: "x"}
	if got := unknown.Error(); !strings.Contains(got, "0x1234") {
		t.Errorf("Error() with unknown code = %q, want it to contain the code", got)
	}
}

func TestCheck(t *testing.T) {
	if err := Check(0, "read"); err != nil {
		t.Errorf("Check(0) = %v, want nil", err)
	}
	err := Check(0x0710, "read")
	if !errors.Is(err, ErrSymbolNotFound) {
		t.Errorf("Check(0x0710) = %v, want ErrSymbolNotFound", err)
	}
	var ae *Error
	if !errors.As(err, &ae) || ae.Op != "read" {
		t.Errorf("Check did not carry the op: %v", err)
	}
}

// TestCodeNameComplete verifies every sentinel code has a case in
// codeName, so error messages are never "unknown".
func TestCodeNameComplete(t *testing.T) {
	sentinels := []*Error{
		NoError,
		ErrInternal, ErrNoRealTime, ErrAllocLockedMem, ErrInsertMailbox,
		ErrWrongReceiveHMsg, ErrTargetPortNotFound, ErrMissingRoute,
		ErrUnknownCmdID, ErrBadTaskID, ErrNoIO, ErrUnknownAmsCmd, ErrWin32Error,
		ErrPortNotConnected, ErrInvalidAmsLength, ErrInvalidAmsNetId,
		ErrLowInstLevel, ErrNoDebugAvailable, ErrPortDisabled,
		ErrPortAlreadyConnected, ErrAmsSyncWin32Error, ErrAmsSyncTimeout,
		ErrAmsSyncError, ErrAmsSyncNoIndexInMap, ErrInvalidAmsPort,
		ErrNoMemoryGlobal, ErrTcpSend, ErrHostUnreachable,
		ErrInvalidAmsFragment, ErrTlsSend, ErrAccessDeniedGlobal,
		ErrNoLockedMemory, ErrResizeMemory, ErrMailboxFull, ErrDebugBoxFull,
		ErrUnknownPortType, ErrRouterNotInitialized, ErrPortAlreadyInUse,
		ErrPortNotRegistered, ErrNoMoreQueues, ErrInvalidPort,
		ErrRouterNotActivated, ErrFragmentBoxFull, ErrFragmentTimeout,
		ErrPortToRemove,
		ErrDeviceError, ErrServiceNotSupported, ErrInvalidGroup, ErrInvalidOffset,
		ErrInvalidAccess, ErrInvalidSize, ErrInvalidData, ErrDeviceNotReady,
		ErrDeviceBusy, ErrInvalidContext, ErrDeviceNoMemory, ErrDeviceInvalidParam,
		ErrDeviceNotFound, ErrDeviceSyntax, ErrDeviceIncompatible, ErrDeviceExists,
		ErrSymbolNotFound, ErrSymbolVersionInvalid, ErrDeviceInvalidState,
		ErrTransModeNotSupported, ErrNotifyHandleInvalid, ErrNotifyClientUnknown,
		ErrNoMoreHandles, ErrInvalidWatchSize, ErrDeviceNotInit, ErrDeviceTimeout,
		ErrNoInterface, ErrInvalidInterface, ErrInvalidClsId, ErrInvalidObjId,
		ErrPending, ErrAborted, ErrWarning, ErrInvalidArrayIdx, ErrSymbolNotActive,
		ErrAccessDenied, ErrLicenseNotFound, ErrLicenseExpired, ErrLicenseExceeded,
		ErrLicenseInvalid, ErrLicenseSystemId, ErrLicenseNoTimeLimit,
		ErrLicenseFutureIssue, ErrLicenseTimeTooLong, ErrDeviceException,
		ErrLicenseDuplicated, ErrSignatureInvalid, ErrCertificateInvalid,
		ErrLicenseOemNotFound, ErrLicenseRestricted, ErrLicenseDemoDenied,
		ErrInvalidFncId, ErrOutOfRange, ErrInvalidAlignment, ErrLicensePlatform,
		ErrForwardPl, ErrForwardDl, ErrForwardRt,
		ErrClientError, ErrClientInvalidParam, ErrListEmpty, ErrVarUsed,
		ErrDupInvokeId, ErrSyncTimeout, ErrW32Error, ErrTimeoutInvalid,
		ErrPortNotOpen, ErrNoAmsAddr, ErrSyncInternal, ErrAddHash, ErrRemoveHash,
		ErrNoMoreSym, ErrSyncResInvalid, ErrSyncPortLocked, ErrRequestCancelled,
		ErrRtInternal, ErrRtBadTimerPeriods, ErrRtInvalidTaskPtr,
		ErrRtInvalidStackPtr, ErrRtPrioExists, ErrRtNoMoreTCB,
		ErrRtNoMoreSemaphores, ErrRtNoMoreQueues, ErrRtExtIrqAlreadyDef,
		ErrRtExtIrqNotDef, ErrRtExtIrqInstallFail, ErrRtIrqlNotLessOrEqual,
		ErrRtVmxNotSupported, ErrRtVmxDisabled, ErrRtVmxControlsMissing,
		ErrRtVmxEnableFails,
	}
	for _, e := range sentinels {
		if msg := e.Error(); strings.Contains(msg, "unknown error") {
			t.Errorf("sentinel 0x%04X formats as unknown: %q", e.Code, msg)
		}
	}
}

// TestCodeNameMatchCHeader spot-checks codes against AdsDef.h values.
func TestCodeNameMatchCHeader(t *testing.T) {
	tests := []struct {
		code uint32
		name string
	}{
		{0x0006, "target port not found"}, // GLOBALERR_TARGET_PORT
		{0x0007, "missing route"},         // GLOBALERR_MISSING_ROUTE
		{0x0506, "port already in use"},   // ROUTERERR_PORTALREADYINUSE
		{0x0507, "port not registered"},   // ROUTERERR_NOTREGISTERED
		{0x0701, "service not supported"}, // ADSERR_DEVICE_SRVNOTSUPP
		{0x0710, "symbol not found"},      // ADSERR_DEVICE_SYMBOLNOTFOUND
		{0x0723, "access denied"},         // ADSERR_DEVICE_ACCESSDENIED
		{0x0745, "timeout elapsed"},       // ADSERR_CLIENT_SYNCTIMEOUT
		{0x0755, "sync port locked"},      // ADSERR_CLIENT_SYNCPORTLOCKED
	}
	for _, tt := range tests {
		got := codeName(tt.code)
		if got != tt.name {
			t.Errorf("code 0x%04X = %q, want %q", tt.code, got, tt.name)
		}
	}
}
