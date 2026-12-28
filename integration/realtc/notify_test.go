//go:build realtc

package realtc

import (
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestNotificationCycle: cycle push + DEL.
func TestNotificationCycle(t *testing.T) {
	c := connect(t)
	h := symHandle(t, c)
	hNotify, ch, err := c.AddNotification(testSymbol(),
		ads.TransServerCycle, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	defer func() { _ = c.DeleteNotification(hNotify) }()
	select {
	case s := <-ch:
		if s.Handle != h {
			t.Errorf("sample handle %d, want %d", s.Handle, h)
		}
		t.Logf("sample: %d bytes % X at %v", len(s.Value), s.Value, s.Timestamp)
	case <-time.After(3 * time.Second):
		t.Fatal("no notification within 3s")
	}
	if err := c.DeleteNotification(hNotify); err != nil {
		t.Fatalf("DeleteNotification: %v", err)
	}
}

// TestNotificationOnCha: on-change push.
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
	hNotify, ch, err := c.AddNotification(testSymbol(),
		ads.TransServerOnCha, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	defer func() {
		_ = c.DeleteNotification(hNotify)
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
