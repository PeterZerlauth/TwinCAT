package router

import (
	"syscall"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestEnsureConnWaitersShareDialOutcome: concurrent
// callers waiting on an in-flight dial inherit its
// failure instead of stacking their own dials.
func TestEnsureConnWaitersShareDialOutcome(t *testing.T) {
	r := newTestRouter()
	t.Cleanup(func() { _ = r.Stop() })

	rt := &route{netId: remoteNetId, gateway: "127.0.0.1:1", owner: r}
	ch := make(chan struct{})
	rt.mu.Lock()
	rt.dialing = true // a dial is already in flight
	rt.dialCh = ch
	rt.mu.Unlock()

	const waiters = 4
	errs := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			_, err := rt.ensureConn()
			errs <- err
		}()
	}

	// Let the waiters block on the in-flight dial.
	time.Sleep(100 * time.Millisecond)

	// Finish the in-flight dial with a host-unreachable
	// failure. dialing stays true so no new dial starts.
	rt.mu.Lock()
	rt.dialErr = &dialError{err: syscall.EHOSTUNREACH}
	close(ch)
	rt.mu.Unlock()

	for i := 0; i < waiters; i++ {
		select {
		case err := <-errs:
			if code := dialErrCode(err); code.Code != ads.ErrHostUnreachable.Code {
				t.Errorf("waiter got %v (0x%04X), want 0x%04X",
					err, code.Code, ads.ErrHostUnreachable.Code)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("a waiter never woke up; it may have re-dialed")
		}
	}
}

// TestDialConnectTimeoutUnderClientDefault: the connect
// phase must fail faster than the client's own deadline
// so a blackhole dial yields a precise AMS code in time.
func TestDialConnectTimeoutUnderClientDefault(t *testing.T) {
	if dialConnectTimeout <= 0 {
		t.Fatalf("dialConnectTimeout=%v must be positive", dialConnectTimeout)
	}
	if dialConnectTimeout >= ads.DefaultTimeout {
		t.Fatalf("dialConnectTimeout=%v must stay under client DefaultTimeout=%v",
			dialConnectTimeout, ads.DefaultTimeout)
	}
}
