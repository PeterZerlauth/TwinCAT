package server

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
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

	// Any state < 20 is accepted (roadmap S1 decision: no transition
	// validation).
	for _, v := range []uint16{0, 1, 5, 6, 15, 16, 19} {
		if err := s.SetState(v, v); err != nil {
			t.Errorf("SetState(%d): %v", v, err)
		}
	}
	// Values >= 20 would make the C++ client throw std::out_of_range, so
	// they are rejected before they can be stored.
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
	// A non-CONFIG state is left alone (e.g. a client that already moved
	// the server somewhere else is not yanked back to RUN).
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
	if err := s.AddSymbol("MAIN.byByte", ads.DTByte, []byte{42}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSymbol("MAIN.byWord", ads.DTWord, []byte{0x02, 0x01}); err != nil {
		t.Fatal(err)
	}
	// AddSymbol's errors pass through unchanged (duplicate name here).
	if err := s.AddSymbol("MAIN.byByte", ads.DTByte, []byte{1}); err == nil {
		t.Fatal("duplicate AddSymbol should fail")
	}
	if err := s.AddReadOnlySymbol("MAIN.roWord", ads.DTWord, []byte{0x02, 0x01}); err != nil {
		t.Fatal(err)
	}
	// AddReadOnlySymbol's errors pass through too (duplicate name here).
	if err := s.AddReadOnlySymbol("MAIN.roWord", ads.DTWord, []byte{0}); err == nil {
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
	if got.DataType != ads.DTByte || !got.Writable || len(got.Value) != 1 || got.Value[0] != 42 {
		t.Fatalf("MAIN.byByte = %+v", got)
	}
	ro, ok := syms["MAIN.roWord"]
	if !ok {
		t.Fatal("MAIN.roWord missing from Symbols()")
	}
	if ro.Writable || ro.Flags&ads.SymFlagReadOnly == 0 || ro.DataType != ads.DTWord {
		t.Fatalf("MAIN.roWord = %+v, want read-only WORD", ro)
	}

	// Snapshot semantics: deleting from the returned map must not touch
	// the table.
	delete(syms, "MAIN.byByte")
	if _, err := s.Table().Get("MAIN.byByte"); err != nil {
		t.Fatalf("table lost symbol after map mutation: %v", err)
	}
}
