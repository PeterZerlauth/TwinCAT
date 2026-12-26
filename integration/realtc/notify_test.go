//go:build realtc

package realtc

import (
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestNotificationCycle: server-cycle push + DEL (0x06/0x07).
func TestNotificationCycle(t *testing.T) {
	c := connect(t)
	h := symHandle(t, c)
	hNotify, ch, err := c.Notifications(testSymbol(),
		ads.TransServerCycle, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	defer func() { _ = c.DelNotification(hNotify) }()
	select {
	case s := <-ch:
		if s.Handle != h {
			t.Errorf("sample handle %d, want %d", s.Handle, h)
		}
		t.Logf("sample: %d bytes % X at %v", len(s.Value), s.Value, s.Timestamp)
	case <-time.After(3 * time.Second):
		t.Fatal("no notification within 3s")
	}
	if err := c.DelNotification(hNotify); err != nil {
		t.Fatalf("DelNotification: %v", err)
	}
}

// TestNotificationOnCha: on-change push; needs ALLOW_WRITE.
func TestNotificationOnCha(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	size := readSize(e)
	orig, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	hNotify, ch, err := c.Notifications(testSymbol(),
		ads.TransServerOnCha, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	defer func() {
		_ = c.DelNotification(hNotify)
		_ = c.WriteByHandle(h, orig)
	}()
	if err := c.WriteByHandle(h, flip(orig)); err != nil {
		t.Fatalf("WriteByHandle: %v", err)
	}
	select {
	case s := <-ch:
		t.Logf("on-change sample: % X at %v", s.Value, s.Timestamp)
	case <-time.After(3 * time.Second):
		t.Fatal("no on-change notification within 3s")
	}
}
