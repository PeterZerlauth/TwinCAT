package server

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func TestNewServerInitialState(t *testing.T) {
	s := NewServer("TESTSERVER", 851)
	if s.Name() != "TESTSERVER" {
		t.Errorf("Name = %q", s.Name())
	}
	st := s.State()
	if st.AdsState != ads.StateConfig || st.DevState != 0 {
		t.Errorf("initial state = %+v, want CONFIG/0", st)
	}
	if s.Table() == nil || s.Table().Len() != 0 {
		t.Errorf("table = %v", s.Table())
	}
}

func TestServerSetState(t *testing.T) {
	s := NewServer("TESTSERVER", 851)

	if err := s.SetState(ads.StateRun, 0); err != nil {
		t.Fatalf("SetState(RUN): %v", err)
	}
	if st := s.State(); st.AdsState != ads.StateRun || st.DevState != 0 {
		t.Errorf("state = %+v", st)
	}

	// Any state < 20 is accepted.
	for _, v := range []uint16{0, 1, 5, 6, 15, 16, 19} {
		if err := s.SetState(v, v); err != nil {
			t.Errorf("SetState(%d): %v", v, err)
		}
	}
	// Values >= 20 are rejected.
	for _, v := range []uint16{20, 255, 65535} {
		if err := s.SetState(v, 0); !errors.Is(err, ads.ErrDeviceInvalidParam) {
			t.Errorf("SetState(adsState=%d): %v, want invalid param", v, err)
		}
		if err := s.SetState(0, v); !errors.Is(err, ads.ErrDeviceInvalidParam) {
			t.Errorf("SetState(devState=%d): %v, want invalid param", v, err)
		}
	}
	// Rejected writes must not have changed the state.
	if st := s.State(); st.AdsState != 19 || st.DevState != 19 {
		t.Errorf("state after rejected writes = %+v", st)
	}
}

func TestServerMarkRegistered(t *testing.T) {
	s := NewServer("TESTSERVER", 851)
	s.markRegistered()
	if st := s.State(); st.AdsState != ads.StateRun {
		t.Errorf("state after registration = %+v, want RUN", st)
	}
	// A non-CONFIG state is left alone.
	s2 := NewServer("TESTSERVER", 851)
	if err := s2.SetState(ads.StateStop, 0); err != nil {
		t.Fatal(err)
	}
	s2.markRegistered()
	if st := s2.State(); st.AdsState != ads.StateStop {
		t.Errorf("state = %+v, want STOP preserved", st)
	}
}

func TestServerStateIsCopy(t *testing.T) {
	s := NewServer("TESTSERVER", 851)
	st := s.State()
	st.AdsState = ads.StateRun // mutate the copy
	if s.State().AdsState != ads.StateConfig {
		t.Errorf("internal state mutated through returned copy")
	}
}

func TestServerAddSymbolAndSymbols(t *testing.T) {
	s := NewServer("TESTSERVER", 851)
	if err := s.AddSymbol("MAIN.byByte", symbol.BYTE, []byte{42}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol("MAIN.byWord", symbol.WORD, []byte{0x02, 0x01}); err != nil {
		t.Fatal(err)
	}
	// AddSymbol's errors pass through unchanged.
	if err := s.AddSymbol("MAIN.byByte", symbol.BYTE, []byte{1}); err == nil {
		t.Fatal("duplicate AddSymbol should fail")
	}
	if err := s.AddReadOnlySymbol("MAIN.roWord", symbol.WORD, []byte{0x02, 0x01}); err != nil {
		t.Fatal(err)
	}
	// AddReadOnlySymbol's errors pass through too.
	if err := s.AddReadOnlySymbol("MAIN.roWord", symbol.WORD, []byte{0}); err == nil {
		t.Fatal("duplicate AddReadOnlySymbol should fail")
	}

	syms := s.Symbols()
	if len(syms) != 3 {
		t.Fatalf("Symbols() = %d entries, want 3", len(syms))
	}
	got, ok := syms["MAIN.byByte"]
	if !ok {
		t.Fatal("MAIN.byByte missing from Symbols()")
	}
	if got.DataType != symbol.BYTE || !got.Writable || len(got.Value) != 1 || got.Value[0] != 42 {
		t.Fatalf("MAIN.byByte = %+v", got)
	}
	ro, ok := syms["MAIN.roWord"]
	if !ok {
		t.Fatal("MAIN.roWord missing from Symbols()")
	}
	if ro.Writable || ro.Flags&symbol.SymFlagReadOnly == 0 || ro.DataType != symbol.WORD {
		t.Fatalf("MAIN.roWord = %+v, want read-only WORD", ro)
	}

	// Deleting from the map must not touch the table.
	delete(syms, "MAIN.byByte")
	if _, err := s.Table().Get("MAIN.byByte"); err != nil {
		t.Fatalf("table lost symbol after map mutation: %v", err)
	}
}
