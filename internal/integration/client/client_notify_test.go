package integration

import (
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func TestClientNotificationsOnCha(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	start := time.Now()
	h, ch, err := c.AddNotification("MAIN.nCounter", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	if h == 0 {
		t.Fatal("AddNotification returned handle 0")
	}

	// A write that changes the value pushes one sample.
	if err := c.WriteAny("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	select {
	case s := <-ch:
		if s.Handle != h {
			t.Errorf("sample handle = %d, want %d", s.Handle, h)
		}
		if len(s.Value) != 4 || s.Value[0] != 7 {
			t.Errorf("sample value = %v, want 7 LE", s.Value)
		}
		if s.Timestamp.Before(start.Add(-time.Second)) {
			t.Errorf("sample timestamp %v predates registration %v", s.Timestamp, start)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after changed write")
	}

	// Rewriting the same value pushes nothing.
	if err := c.WriteAny("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write same: %v", err)
	}
	select {
	case s := <-ch:
		t.Fatalf("unexpected sample on unchanged write: %+v", s)
	case <-time.After(300 * time.Millisecond):
	}

	// A different value pushes again.
	if err := c.WriteAny("MAIN.nCounter", int32(8)); err != nil {
		t.Fatalf("Write 8: %v", err)
	}
	select {
	case s := <-ch:
		if len(s.Value) != 4 || s.Value[0] != 8 {
			t.Errorf("sample value = %v, want 8 LE", s.Value)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after second changed write")
	}

	// DEL closes the channel; no samples in flight.
	if err := c.DeleteNotification(h); err != nil {
		t.Fatalf("DeleteNotification: %v", err)
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("channel still open after DEL")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after DEL")
	}
}

// TestClientStringNotifications: string pushes.
// They carry whole NUL-terminated buffers.
func TestClientStringNotifications(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// STRING(6) buffer: 7 bytes (text + NUL + pad).
	h, ch, err := c.AddNotification("MAIN.greeting", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("AddNotification STRING: %v", err)
	}
	if err := c.WriteAny("MAIN.greeting", "world"); err != nil {
		t.Fatalf("Write STRING: %v", err)
	}
	select {
	case s := <-ch:
		if s.Handle != h {
			t.Errorf("sample handle = %d, want %d", s.Handle, h)
		}
		if len(s.Value) != 7 {
			t.Fatalf("sample value = % X, want the whole 7-byte STRING buffer", s.Value)
		}
		v, derr := symbol.DecodeValue(symbol.STRING, s.Value)
		if derr != nil {
			t.Fatalf("decode STRING sample: %v", derr)
		}
		if v != "world" {
			t.Errorf("decoded STRING sample = %q, want %q", v, "world")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after STRING write")
	}

	// An unchanged write pushes nothing;
	// ONCHA compares the whole buffer.
	if err := c.WriteAny("MAIN.greeting", "world"); err != nil {
		t.Fatalf("Write same STRING: %v", err)
	}
	select {
	case s := <-ch:
		t.Fatalf("unexpected sample on unchanged STRING write: %+v", s)
	case <-time.After(300 * time.Millisecond):
	}

	if err := c.DeleteNotification(h); err != nil {
		t.Fatalf("DeleteNotification STRING: %v", err)
	}

	// WSTRING(2) buffer: 6 bytes (UTF-16LE + NUL).
	wh, wch, err := c.AddNotification("MAIN.wname", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("AddNotification WSTRING: %v", err)
	}
	if err := c.WriteAny("MAIN.wname", "ho"); err != nil {
		t.Fatalf("Write WSTRING: %v", err)
	}
	select {
	case s := <-wch:
		if s.Handle != wh {
			t.Errorf("sample handle = %d, want %d", s.Handle, wh)
		}
		if len(s.Value) != 6 {
			t.Fatalf("sample value = % X, want the whole 6-byte WSTRING buffer", s.Value)
		}
		v, derr := symbol.DecodeValue(symbol.WSTRING, s.Value)
		if derr != nil {
			t.Fatalf("decode WSTRING sample: %v", derr)
		}
		if v != "ho" {
			t.Errorf("decoded WSTRING sample = %q, want %q", v, "ho")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after WSTRING write")
	}
	if err := c.DeleteNotification(wh); err != nil {
		t.Fatalf("DeleteNotification WSTRING: %v", err)
	}
}

func TestClientNotificationsCycle(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	h, ch, err := c.AddNotification("MAIN.byFlag", ads.TransServerCycle, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}

	// The 20ms ticker should push at least twice.
	// The channel drops the oldest when full.
	count := 0
	timeout := time.After(2 * time.Second)
loop:
	for count < 2 {
		select {
		case s := <-ch:
			if s.Handle != h {
				t.Errorf("sample handle = %d, want %d", s.Handle, h)
			}
			if len(s.Value) != 1 {
				t.Errorf("sample value = %v, want 1 byte (BOOL)", s.Value)
			}
			count++
		case <-timeout:
			break loop
		}
	}
	if count < 2 {
		t.Fatalf("cycle mode delivered %d samples in 2s, want at least 2", count)
	}

	// DEL stops the ticker and closes the channel.
	// In-flight ticks may race the DEL and drop.
	if err := c.DeleteNotification(h); err != nil {
		t.Fatalf("DeleteNotification: %v", err)
	}
	closed := false
	drainDeadline := time.After(2 * time.Second)
	for !closed {
		select {
		case _, ok := <-ch:
			closed = !ok
		case <-drainDeadline:
			t.Fatal("channel not closed after DEL")
		}
	}
}

func TestClientNotificationsErrors(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// Unknown symbol: resolution fails before ADD.
	if _, _, err := c.AddNotification("MAIN.nope", ads.TransServerCycle, time.Millisecond); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("AddNotification unknown symbol: err = %v, want ErrSymbolNotFound", err)
	}

	// Cycle time below the server's 1ms floor.
	if _, _, err := c.AddNotification("MAIN.nCounter", ads.TransServerCycle, 500*time.Microsecond); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("AddNotification fast cycle: err = %v, want ErrDeviceInvalidParam", err)
	}

	// Unsupported trans mode.
	if _, _, err := c.AddNotification("MAIN.nCounter", 99, 0); !errors.Is(err, ads.ErrTransModeNotSupported) {
		t.Errorf("AddNotification bad trans mode: err = %v, want ErrTransModeNotSupported", err)
	}

	// Close closes every live sample channel.
	_, ch, err := c.AddNotification("MAIN.nCounter", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("channel still open after Close")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after Close")
	}
}
