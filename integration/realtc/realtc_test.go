//go:build realtc

package realtc

import (
	"bytes"
	"os"
	"strconv"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// env returns the env value or the default.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envSet reports whether the env var is set.
func envSet(key string) bool { return os.Getenv(key) != "" }

// connect dials the router and binds the target PLC.
func connect(t *testing.T) *client.Client {
	t.Helper()
	netID := os.Getenv("REALTC_NETID")
	if netID == "" {
		t.Skip("set REALTC_NETID (PLC AMS NetId) to run")
	}
	c, err := client.Dial(env("REALTC_ROUTER", "127.0.0.1:48898"))
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	port, err := strconv.ParseUint(env("REALTC_PORT", "851"), 10, 16)
	if err != nil {
		t.Fatalf("REALTC_PORT: %v", err)
	}
	if err := c.Connect(netID, uint16(port)); err != nil {
		t.Fatalf("connect %s port %d: %v", netID, port, err)
	}
	return c
}

// testSymbol returns the configured test symbol.
func testSymbol() string { return env("REALTC_SYMBOL", "MAIN.byByte") }

// symInfo fetches the test symbol's info entry.
func symInfo(t *testing.T, c *client.Client) ads.SymbolEntry {
	t.Helper()
	e, err := c.SymbolInfo(testSymbol())
	if err != nil {
		t.Fatalf("SymbolInfo(%s): %v", testSymbol(), err)
	}
	return e
}

// symHandle resolves the test symbol's handle.
func symHandle(t *testing.T, c *client.Client) uint32 {
	t.Helper()
	h, err := c.CreateVariableHandle(testSymbol())
	if err != nil {
		t.Fatalf("CreateVariableHandle(%s): %v", testSymbol(), err)
	}
	if h == 0 {
		t.Fatalf("CreateVariableHandle(%s): zero handle", testSymbol())
	}
	return h
}

// readSize picks a safe read size for the symbol.
func readSize(e ads.SymbolEntry) uint32 {
	if e.Size == 0 || e.Size > 64 {
		return 1
	}
	return e.Size
}

// writeGuard skips invasive write tests.
func writeGuard(t *testing.T) {
	t.Helper()
	if !envSet("REALTC_ALLOW_WRITE") {
		t.Skip("set REALTC_ALLOW_WRITE=1 to run")
	}
}

// flip copies data and toggles its first byte.
func flip(data []byte) []byte {
	out := append([]byte(nil), data...)
	out[0] ^= 0xFF
	return out
}

// TestReadDeviceInfo: CmdReadDeviceInfo (0x01).
func TestReadDeviceInfo(t *testing.T) {
	c := connect(t)
	di, err := c.ReadDeviceInfo()
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if di.Name == "" {
		t.Fatal("empty device name")
	}
	t.Logf("device %q v%d.%d b%d", di.Name, di.Version, di.Revision, di.Build)
}

// TestReadState: CmdReadState (0x04).
func TestReadState(t *testing.T) {
	c := connect(t)
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	t.Logf("adsState=%d devState=%d", st.AdsState, st.DevState)
}

// TestWriteControl: CmdWriteControl (0x05); opt-in.
func TestWriteControl(t *testing.T) {
	if !envSet("REALTC_ALLOW_STATE") {
		t.Skip("set REALTC_ALLOW_STATE=1 to run")
	}
	c := connect(t)
	if err := c.SetState(client.State{AdsState: ads.StateRun}); err != nil {
		t.Fatalf("SetState(RUN): %v", err)
	}
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	t.Logf("after RUN: adsState=%d devState=%d", st.AdsState, st.DevState)
}

// TestReadByHandle: CreateVariableHandle (0xF003) + read 0xF005.
func TestReadByHandle(t *testing.T) {
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	data, err := c.ReadByHandle(h, readSize(e))
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("empty read result")
	}
	t.Logf("handle %d, %d bytes: % X", h, len(data), data)
}

// TestReadByName: CmdRead (0x02) on 0xF004.
func TestReadByName(t *testing.T) {
	c := connect(t)
	e := symInfo(t, c)
	data, err := c.ReadByName(testSymbol(), readSize(e))
	if err != nil {
		t.Fatalf("ReadByName: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("empty read result")
	}
}

// TestReadRaw: raw read on 0xF005.
func TestReadRaw(t *testing.T) {
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	data, err := c.ReadRaw(ads.IGrpSymValByHnd, h, readSize(e))
	if err != nil {
		t.Fatalf("ReadRaw: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("empty read result")
	}
}

// TestReadTyped: typed Read on the test symbol.
func TestReadTyped(t *testing.T) {
	c := connect(t)
	v, err := c.Read(testSymbol())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	t.Logf("Read(%s) = %T %v", testSymbol(), v, v)
}

// TestWriteByName: CmdWrite (0x03) on 0xF004 + restore.
func TestWriteByName(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	size := readSize(e)
	orig, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	mod := flip(orig)
	if err := c.WriteByName(testSymbol(), mod); err != nil {
		t.Fatalf("WriteByName: %v", err)
	}
	back, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(back, mod) {
		t.Fatalf("write-by-name: got % X want % X", back, mod)
	}
	if err := c.WriteByName(testSymbol(), orig); err != nil {
		t.Fatalf("restore: %v", err)
	}
}

// TestWriteByHandle: CmdWrite (0x03) on 0xF005 + restore.
func TestWriteByHandle(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	size := readSize(e)
	orig, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	mod := flip(orig)
	if err := c.WriteByHandle(h, mod); err != nil {
		t.Fatalf("WriteByHandle: %v", err)
	}
	back, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(back, mod) {
		t.Fatalf("write-by-handle: got % X want % X", back, mod)
	}
	if err := c.WriteByHandle(h, orig); err != nil {
		t.Fatalf("restore: %v", err)
	}
}

// TestWriteRaw: WriteRaw on 0xF005 + restore.
func TestWriteRaw(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	size := readSize(e)
	orig, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	mod := flip(orig)
	if err := c.WriteRaw(ads.IGrpSymValByHnd, h, mod); err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	back, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(back, mod) {
		t.Fatalf("write-raw: got % X want % X", back, mod)
	}
	if err := c.WriteRaw(ads.IGrpSymValByHnd, h, orig); err != nil {
		t.Fatalf("restore: %v", err)
	}
}

// TestWriteTyped: Write; size-1 symbols only.
func TestWriteTyped(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	e := symInfo(t, c)
	if e.Size != 1 {
		t.Skipf("typed write needs a size-1 symbol, got %d", e.Size)
	}
	h := symHandle(t, c)
	orig, err := c.ReadByHandle(h, 1)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	if err := c.Write(testSymbol(), uint8(42)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	back, err := c.ReadByHandle(h, 1)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if back[0] != 42 {
		t.Fatalf("typed write: got %d want 42", back[0])
	}
	if err := c.WriteByHandle(h, orig); err != nil {
		t.Fatalf("restore: %v", err)
	}
}

// TestReadWrite: atomic read+write (0x09) + restore.
func TestReadWrite(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	size := readSize(e)
	orig, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	mod := flip(orig)
	got, err := c.ReadWrite(ads.IGrpSymValByHnd, h, size, mod)
	if err != nil {
		t.Fatalf("ReadWrite: %v", err)
	}
	if !bytes.Equal(got, orig) {
		t.Fatalf("ReadWrite returned % X, want original % X", got, orig)
	}
	back, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(back, mod) {
		t.Fatalf("ReadWrite write: got % X want % X", back, mod)
	}
	if _, err := c.ReadWrite(ads.IGrpSymValByHnd, h, size, orig); err != nil {
		t.Fatalf("restore: %v", err)
	}
}

// TestReadWriteByHandle: ReadWriteByHandle + restore.
func TestReadWriteByHandle(t *testing.T) {
	writeGuard(t)
	c := connect(t)
	e := symInfo(t, c)
	h := symHandle(t, c)
	size := readSize(e)
	orig, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	mod := flip(orig)
	got, err := c.ReadWriteByHandle(h, size, mod)
	if err != nil {
		t.Fatalf("ReadWriteByHandle: %v", err)
	}
	if !bytes.Equal(got, orig) {
		t.Fatalf("got % X, want original % X", got, orig)
	}
	back, err := c.ReadByHandle(h, size)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(back, mod) {
		t.Fatalf("write: got % X want % X", back, mod)
	}
	if _, err := c.ReadWriteByHandle(h, size, orig); err != nil {
		t.Fatalf("restore: %v", err)
	}
}
