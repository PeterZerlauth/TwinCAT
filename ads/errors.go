package ads

import (
	"errors"
	"fmt"
)

// Error is an ADS protocol error with a return code.
// Op names the failed operation for context.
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

// Is matches by ADS code, so errors.Is works by code.
func (e *Error) Is(target error) bool {
	var t *Error
	if !errors.As(target, &t) {
		return false
	}
	return e.Code == t.Code
}

// Check converts an ADS return code into an error.
// Nil for 0, otherwise an *Error for the code.
func Check(code uint32, op string) error {
	if code == 0 {
		return nil
	}
	return &Error{Code: code, Op: op}
}

// ErrorCode returns the ADS code of err, or
// ErrDeviceError.Code for non-ADS errors.
func ErrorCode(err error) uint32 {
	var ae *Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ErrDeviceError.Code
}
