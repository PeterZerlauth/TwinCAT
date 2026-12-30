package server

import (
	"fmt"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// cowCopyThreshold is the value size at which the COW
// copy moves outside the table lock. Below it, one lock
// hold beats the second acquisition (measured).
const cowCopyThreshold = 512

// setSizeErr formats the length-mismatch write error.
func setSizeErr(verb, name string, want, got int) error {
	return symError(ads.ErrDeviceInvalidParam.Code,
		fmt.Sprintf("%s symbol %s: needs %d bytes, got %d", verb, strconv.Quote(name), want, got))
}

// livePublish decodes value into s's live Go value and
// returns its canonical image, so Value stays equal to
// encode(live). Caller holds t.mu; size is validated.
func livePublish(verb, name string, s *Symbol, value []byte) ([]byte, error) {
	if err := s.live.decode(value); err != nil {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			verb+" symbol "+strconv.Quote(name)+": "+err.Error())
	}
	return s.live.encode()
}

// lookupWritable resolves name for a value write,
// checking existence and writability. Caller holds t.mu.
func (t *SymbolTable) lookupWritable(verb, name string) (*Symbol, error) {
	s, ok := t.symbols[name]
	if !ok {
		return nil, symError(ads.ErrSymbolNotFound.Code, verb+" symbol "+strconv.Quote(name))
	}
	if !s.Writable {
		return nil, symError(ads.ErrAccessDenied.Code, verb+" read-only symbol "+strconv.Quote(name))
	}
	return s, nil
}

// Set writes value to the named symbol.
// The length must match the symbol's size exactly.
func (t *SymbolTable) Set(name string, value []byte) error {
	_, err := t.SetWithOld(name, value)
	return err
}

// SetWithOld writes a value and returns the old one.
// Small values copy under the lock; large values copy
// outside it, then revalidate and publish atomically.
func (t *SymbolTable) SetWithOld(name string, value []byte) ([]byte, error) {
	if len(value) < cowCopyThreshold {
		old, _, err := t.setOneHold("set", name, value)
		return old, err
	}
	old, _, err := t.setTwoPhase("set", name, value)
	return old, err
}

// ReadWrite applies value and returns the result.
// The write publishes before the read returns; the
// published bytes are the post-write value.
func (t *SymbolTable) ReadWrite(name string, value []byte) ([]byte, error) {
	if len(value) < cowCopyThreshold {
		_, fresh, err := t.setOneHold("read/write", name, value)
		return fresh, err
	}
	_, fresh, err := t.setTwoPhase("read/write", name, value)
	return fresh, err
}

// setOneHold validates and publishes value under a single
// lock hold, returning the old and the published array.
// It serves values below cowCopyThreshold.
func (t *SymbolTable) setOneHold(verb, name string, value []byte) (old, fresh []byte, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, err := t.lookupWritable(verb, name)
	if err != nil {
		return nil, nil, err
	}
	if len(value) != len(s.Value) {
		return nil, nil, setSizeErr(verb, name, len(s.Value), len(value))
	}
	old = s.Value
	if s.live != nil {
		// Live: decode into the Go value and publish
		// its canonical encoding (Value == encode(live)).
		fresh, err := livePublish(verb, name, s, value)
		if err != nil {
			return nil, nil, err
		}
		s.Value = fresh
		return old, fresh, nil
	}
	// COW: publish a fresh array; the old one is
	// orphaned, so readers holding it stay race-free.
	s.Value = append(make([]byte, 0, len(value)), value...)
	return old, s.Value, nil
}

// setTwoPhase copies value outside the lock, then
// revalidates and publishes it under the lock, returning
// the old and the published array.
func (t *SymbolTable) setTwoPhase(verb, name string, value []byte) (old, fresh []byte, err error) {
	t.mu.Lock()
	s, err := t.lookupWritable(verb, name)
	if err != nil {
		t.mu.Unlock()
		return nil, nil, err
	}
	if len(value) != len(s.Value) {
		t.mu.Unlock()
		return nil, nil, setSizeErr(verb, name, len(s.Value), len(value))
	}
	t.mu.Unlock()

	// COW copy outside the lock: value is request-local,
	// so the copy races with nothing.
	fresh = append(make([]byte, 0, len(value)), value...)

	t.mu.Lock()
	defer t.mu.Unlock()
	// A concurrent symbol download may have resized or
	// locked the symbol; revalidate before publishing.
	if !s.Writable {
		return nil, nil, symError(ads.ErrAccessDenied.Code, verb+" read-only symbol "+strconv.Quote(name))
	}
	if len(value) != len(s.Value) {
		return nil, nil, setSizeErr(verb, name, len(s.Value), len(value))
	}
	old = s.Value
	if s.live != nil {
		canon, err := livePublish(verb, name, s, value)
		if err != nil {
			return nil, nil, err
		}
		s.Value = canon
		return old, canon, nil
	}
	s.Value = fresh
	return old, fresh, nil
}

// setByHandle writes value to the symbol behind
// handle h and returns its name for notifications.
func (t *SymbolTable) setByHandle(h uint32, value []byte) (string, error) {
	name, _, err := t.applyByHandle("set", h, value)
	return name, err
}

// readWriteByHandle applies value to the symbol behind
// handle h, returning its name and the published value.
func (t *SymbolTable) readWriteByHandle(h uint32, value []byte) (string, []byte, error) {
	return t.applyByHandle("read/write", h, value)
}

// applyByHandle validates h and publishes value; small
// values take one lock hold, large ones two.
func (t *SymbolTable) applyByHandle(verb string, h uint32, value []byte) (string, []byte, error) {
	if len(value) < cowCopyThreshold {
		return t.setHandleOneHold(verb, h, value)
	}
	return t.setHandleTwoPhase(verb, h, value)
}

// setHandleOneHold validates h and publishes a copy of
// value under a single lock hold, returning the name
// and the published array.
func (t *SymbolTable) setHandleOneHold(verb string, h uint32, value []byte) (string, []byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, err := t.lookupHandle(h)
	if err != nil {
		return "", nil, err
	}
	if !s.Writable {
		return "", nil, symError(ads.ErrAccessDenied.Code, verb+" read-only symbol "+strconv.Quote(s.Name))
	}
	if len(value) != len(s.Value) {
		return "", nil, setSizeErr(verb, s.Name, len(s.Value), len(value))
	}
	if s.live != nil {
		fresh, err := livePublish(verb, s.Name, s, value)
		if err != nil {
			return "", nil, err
		}
		s.Value = fresh
		return s.Name, fresh, nil
	}
	s.Value = append(make([]byte, 0, len(value)), value...)
	return s.Name, s.Value, nil
}

// setHandleTwoPhase copies value outside the lock, then
// revalidates and publishes it under the lock.
func (t *SymbolTable) setHandleTwoPhase(verb string, h uint32, value []byte) (string, []byte, error) {
	t.mu.Lock()
	s, err := t.lookupHandle(h)
	if err != nil {
		t.mu.Unlock()
		return "", nil, err
	}
	if !s.Writable {
		t.mu.Unlock()
		return "", nil, symError(ads.ErrAccessDenied.Code, verb+" read-only symbol "+strconv.Quote(s.Name))
	}
	if len(value) != len(s.Value) {
		t.mu.Unlock()
		return "", nil, setSizeErr(verb, s.Name, len(s.Value), len(value))
	}
	t.mu.Unlock()

	// COW copy outside the lock: value is request-local,
	// so the copy races with nothing.
	fresh := append(make([]byte, 0, len(value)), value...)

	t.mu.Lock()
	defer t.mu.Unlock()
	// A concurrent symbol download may have resized or
	// locked the symbol; revalidate before publishing.
	if !s.Writable {
		return "", nil, symError(ads.ErrAccessDenied.Code, verb+" read-only symbol "+strconv.Quote(s.Name))
	}
	if len(value) != len(s.Value) {
		return "", nil, setSizeErr(verb, s.Name, len(s.Value), len(value))
	}
	if s.live != nil {
		canon, err := livePublish(verb, s.Name, s, value)
		if err != nil {
			return "", nil, err
		}
		s.Value = canon
		return s.Name, canon, nil
	}
	s.Value = fresh
	return s.Name, fresh, nil
}
