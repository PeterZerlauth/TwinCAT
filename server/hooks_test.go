package server

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Handler override hook tests.

func TestHooksOnReadOverride(t *testing.T) {
	s := testServer(t)
	var (
		gotGroup   uint
		gotOffset  uint
		gotLength  int
		sawRequest bool
	)
	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
		sawRequest = true
		gotGroup, gotOffset, gotLength = indexGroup, indexOffset, length
		switch {
		case indexGroup == 0xFFFF: // a group the server does not know
			return []byte{0xAA, 0xBB}, nil
		case indexGroup == uint(ads.IGrpSymUpload):
			return []byte{1, 2, 3, 4, 5, 6}, nil // longer than asked → clamped
		case indexGroup == uint(ads.IGrpSymValByHnd):
			// Serve a built-in group from the table.
			sym, err := s.Table().GetByHandle(uint32(indexOffset))
			if err != nil {
				return nil, err
			}
			return sym.Value, nil
		}
		return nil, symError(ads.ErrInvalidGroup.Code, "hook: unknown group")
	}

	callRead := func(payload []byte) []byte {
		t.Helper()
		_, resp, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdRead), payload)
		if err != nil {
			t.Fatalf("HandleFrame: %v", err)
		}
		return resp
	}

	// Custom group: hook sees the request args.
	payload := callRead(readPayload(0xFFFF, 7, 2))
	if u32At(payload, 0) != 0 || u32At(payload, 4) != 2 ||
		!bytes.Equal(payload[8:], []byte{0xAA, 0xBB}) {
		t.Errorf("hook read payload = %v, want {0, 2, AABB}", payload)
	}
	if !sawRequest || gotGroup != 0xFFFF || gotOffset != 7 || gotLength != 2 {
		t.Errorf("hook args = (%d, %d, %d), want (0xFFFF, 7, 2)",
			gotGroup, gotOffset, gotLength)
	}

	// Hook data clamps to the requested size.
	payload = callRead(readPayload(ads.IGrpSymUpload, 0, 3))
	if u32At(payload, 4) != 3 || !bytes.Equal(payload[8:], []byte{1, 2, 3}) {
		t.Errorf("clamped payload = %v, want length 3, data 010203", payload)
	}

	// ads.NoError counts as success: the data still goes out.
	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
		return []byte{9, 9, 9, 9}, ads.NoError
	}
	payload = callRead(readPayload(0xFFFF, 0, 2))
	if u32At(payload, 0) != 0 || u32At(payload, 4) != 2 ||
		!bytes.Equal(payload[8:], []byte{9, 9}) {
		t.Errorf("NoError payload = %v, want {0, 2, 0909}", payload)
	}

	// The hook serves a built-in group itself.
	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
		sym, err := s.Table().GetByHandle(uint32(indexOffset))
		if err != nil {
			return nil, err
		}
		return sym.Value, nil
	}
	payload = callRead(readPayload(ads.IGrpSymValByHnd, 1, 4))
	if u32At(payload, 0) != 0 || !bytes.Equal(payload[8:], []byte{42, 0, 0, 0}) {
		t.Errorf("table-backed payload = %v, want nCounter 42", payload)
	}

	// Hook error: 8-byte read-error shape.
	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
		return nil, symError(ads.ErrAccessDenied.Code, "hook denies")
	}
	payload = callRead(readPayload(ads.IGrpSymValByHnd, 1, 4))
	if len(payload) != 8 || u32At(payload, 0) != uint32(ads.ErrAccessDenied.Code) ||
		u32At(payload, 4) != 0 {
		t.Errorf("read error payload = %v, want {AccessDenied, 0}", payload)
	}
}

func TestHooksOnReadNilBuiltin(t *testing.T) {
	s := testServer(t)
	// Hook nil: built-in groups serve the request.
	_, payload := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nCounter")...))
	if u32At(payload, 0) != 0 || !bytes.Equal(payload[8:], []byte{42, 0, 0, 0}) {
		t.Errorf("built-in read payload = %v, want nCounter 42", payload)
	}
}

func TestHooksOnWriteOverride(t *testing.T) {
	s := testServer(t)
	var (
		gotGroup uint
		gotData  []byte
	)
	s.OnWrite = func(indexGroup, indexOffset uint, data []byte) error {
		switch {
		case indexGroup == 0xFFFF: // a group the server does not know
			gotGroup = indexGroup
			gotData = data
			return nil // accept silently
		case indexGroup == uint(ads.IGrpSymValByHnd) && indexOffset == 2:
			return symError(ads.ErrAccessDenied.Code, "hook denies")
		}
		return nil // take over without writing: the built-in never runs
	}

	// Custom group: the hook sees the data.
	_, payload := call(t, s, ads.CmdWrite, readPayload(0xFFFF, 0, 3, 1, 2, 3))
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Errorf("custom-group write payload = %v, want {0}", payload)
	}
	if gotGroup != 0xFFFF || !bytes.Equal(gotData, []byte{1, 2, 3}) {
		t.Errorf("hook saw (group %#X, data %v), want (0xFFFF, 010203)",
			gotGroup, gotData)
	}

	// Hook error reaches the client as the result code.
	_, payload = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 2, 1, 0))
	if len(payload) != 4 || u32At(payload, 0) != uint32(ads.ErrAccessDenied.Code) {
		t.Errorf("hook error payload = %v, want {AccessDenied}", payload)
	}

	// Takeover: byFlag keeps its value.
	sym, err := s.table.Get("MAIN.byFlag")
	if err != nil || !bytes.Equal(sym.Value, []byte{1}) {
		t.Errorf("byFlag = %v, %v; want untouched {1}", sym, err)
	}
}

func TestHooksOnWriteNilBuiltin(t *testing.T) {
	s := testServer(t)
	// Hook nil → the built-in write lands in the table.
	_, payload := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 4, 7, 0, 0, 0))
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Fatalf("built-in write payload = %v, want {0}", payload)
	}
	sym, err := s.table.Get("MAIN.nCounter")
	if err != nil || !bytes.Equal(sym.Value, []byte{7, 0, 0, 0}) {
		t.Errorf("nCounter = %v, %v; want 7", sym, err)
	}
}

func TestHooksOnReadWriteOverride(t *testing.T) {
	s := testServer(t)
	var gotWrite []byte
	s.OnReadWrite = func(indexGroup, indexOffset uint, readSize int, writeData []byte) ([]byte, error) {
		switch {
		case indexGroup == 0xFFFF:
			gotWrite = writeData
			return []byte{9}, nil
		case indexGroup == uint(ads.IGrpSymValByHnd) && indexOffset == 1:
			return nil, symError(ads.ErrDeviceError.Code, "hook fails")
		}
		return nil, symError(ads.ErrInvalidGroup.Code, "hook: unknown group")
	}

	// Custom group: the hook answers and sees the write data.
	_, payload := call(t, s, ads.CmdReadWrite, rwPayload(0xFFFF, 0, 1, 5))
	if u32At(payload, 0) != 0 || u32At(payload, 4) != 1 || payload[8] != 9 {
		t.Errorf("hook read/write payload = %v, want {0, 1, 9}", payload)
	}
	if !bytes.Equal(gotWrite, []byte{5}) {
		t.Errorf("hook write data = %v, want {5}", gotWrite)
	}

	// Hook error: 8-byte read-error shape.
	_, payload = call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSymValByHnd, 1, 4))
	if len(payload) != 8 || u32At(payload, 0) != uint32(ads.ErrDeviceError.Code) {
		t.Errorf("hook error payload = %v, want {DeviceError, 0}", payload)
	}
}

func TestHooksOnReadWriteNilBuiltin(t *testing.T) {
	s := testServer(t)
	// Hook nil → the built-in name→handle lookup still works.
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSymHndByName, 0, 4, []byte("MAIN.nCounter")...))
	if u32At(payload, 0) != 0 || u32At(payload, 4) != 4 || u32At(payload, 8) != 1 {
		t.Errorf("built-in payload = %v, want handle 1", payload)
	}
}

// Symbolic (by-name) hook tests.

func TestHooksOnReadBySymbol(t *testing.T) {
	s := testServer(t)
	var (
		gotName   string
		gotLength int
	)
	s.OnReadBySymbol = func(name string, length int) ([]byte, error) {
		gotName, gotLength = name, length
		if name == "MAIN.nCounter" {
			return []byte{7, 0, 0, 0, 0}, nil // longer than asked → clamped
		}
		return nil, symError(ads.ErrSymbolNotFound.Code, "no such symbol")
	}

	// Name-based read: hook gets the symbol name.
	_, payload := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nCounter")...))
	if u32At(payload, 0) != 0 || u32At(payload, 4) != 4 ||
		!bytes.Equal(payload[8:], []byte{7, 0, 0, 0}) {
		t.Errorf("symbolic read payload = %v, want {0, 4, 07000000}", payload)
	}
	if gotName != "MAIN.nCounter" || gotLength != 4 {
		t.Errorf("hook args = (%q, %d), want (MAIN.nCounter, 4)", gotName, gotLength)
	}

	// Hook error: 8-byte read-error.
	_, payload = call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nope")...))
	if len(payload) != 8 || u32At(payload, 0) != uint32(ads.ErrSymbolNotFound.Code) {
		t.Errorf("symbolic read error payload = %v, want {SymbolNotFound, 0}", payload)
	}
}

func TestHooksOnWriteBySymbol(t *testing.T) {
	s := testServer(t)
	var (
		gotName string
		gotData []byte
	)
	s.OnWriteBySymbol = func(name string, data []byte) error {
		gotName, gotData = name, data
		if name == "MAIN.nCounter" {
			return nil
		}
		return symError(ads.ErrSymbolNotFound.Code, "no such symbol")
	}

	// Name-based write: hook gets name and value.
	data := append([]byte("MAIN.nCounter\x00"), 7, 0, 0, 0)
	_, payload := call(t, s, ads.CmdWrite,
		readPayload(ads.IGrpSymValByName, 0, uint32(len(data)), data...))
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Fatalf("symbolic write payload = %v, want {0}", payload)
	}
	if gotName != "MAIN.nCounter" || !bytes.Equal(gotData, []byte{7, 0, 0, 0}) {
		t.Errorf("hook args = (%q, %v), want (MAIN.nCounter, 07000000)", gotName, gotData)
	}
	sym, err := s.table.Get("MAIN.nCounter")
	if err != nil || !bytes.Equal(sym.Value, []byte{42, 0, 0, 0}) {
		t.Errorf("nCounter = %v, %v; want untouched 42", sym, err)
	}
}

func TestHooksOnReadWriteBySymbol(t *testing.T) {
	s := testServer(t)
	var gotName string
	s.OnReadWriteBySymbol = func(name string, readSize int, writeData []byte) ([]byte, error) {
		gotName = name
		if name == "MAIN.nCounter" {
			return []byte{9, 9, 9, 9}, nil
		}
		return nil, symError(ads.ErrSymbolNotFound.Code, "no such symbol")
	}

	// Name-based read/write: hook gets the name.
	_, payload := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nCounter")...))
	if u32At(payload, 0) != 0 || u32At(payload, 4) != 4 ||
		!bytes.Equal(payload[8:], []byte{9, 9, 9, 9}) {
		t.Errorf("symbolic read/write payload = %v, want {0, 4, 09090909}", payload)
	}
	if gotName != "MAIN.nCounter" {
		t.Errorf("hook name = %q, want MAIN.nCounter", gotName)
	}
}

func TestHooksSymbolicRoutingSkipsRawHook(t *testing.T) {
	s := testServer(t)
	rawCalled := false
	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
		rawCalled = true
		return []byte{1, 1, 1, 1}, nil
	}
	// Name-based reads skip the raw hook.
	_, payload := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nCounter")...))
	if rawCalled {
		t.Errorf("raw OnRead must not serve name-based groups")
	}
	if u32At(payload, 0) != 0 || !bytes.Equal(payload[8:], []byte{42, 0, 0, 0}) {
		t.Errorf("payload = %v, want built-in nCounter 42", payload)
	}
}
