package ads

import "testing"

// TestControlPayloadRoundTrips checks every control-plane payload
// encode→parse round-trip.
func TestControlPayloadRoundTrips(t *testing.T) {
	netId := NetId{192, 168, 1, 20, 1, 1}

	t.Run("OpenPortRequest", func(t *testing.T) {
		got, err := ParseOpenPortRequest(OpenPortRequest{NetId: netId}.Encode())
		if err != nil || got.NetId != netId {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("OpenPortResponse", func(t *testing.T) {
		got, err := ParseOpenPortResponse(OpenPortResponse{Result: 0, Port: 30007}.Encode())
		if err != nil || got.Result != 0 || got.Port != 30007 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("ClosePortRequest", func(t *testing.T) {
		got, err := ParseClosePortRequest(ClosePortRequest{Port: 30007}.Encode())
		if err != nil || got.Port != 30007 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("ResultResponse", func(t *testing.T) {
		got, err := ParseResultResponse(ResultResponse{Result: 0x0506}.Encode())
		if err != nil || got.Result != 0x0506 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("RegisterPortRequest", func(t *testing.T) {
		got, err := ParseRegisterPortRequest(RegisterPortRequest{NetId: netId, Port: 851}.Encode())
		if err != nil || got.NetId != netId || got.Port != 851 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})
}

// TestControlPayloadShortInput checks the parsers reject truncated input.
func TestControlPayloadShortInput(t *testing.T) {
	if _, err := ParseOpenPortRequest([]byte{1, 2}); err == nil {
		t.Fatal("ParseOpenPortRequest: want error on short input")
	}
	if _, err := ParseOpenPortResponse([]byte{1, 2, 3}); err == nil {
		t.Fatal("ParseOpenPortResponse: want error on short input")
	}
	if _, err := ParseClosePortRequest([]byte{1}); err == nil {
		t.Fatal("ParseClosePortRequest: want error on short input")
	}
	if _, err := ParseResultResponse([]byte{1, 2}); err == nil {
		t.Fatal("ParseResultResponse: want error on short input")
	}
	if _, err := ParseRegisterPortRequest([]byte{1, 2, 3}); err == nil {
		t.Fatal("ParseRegisterPortRequest: want error on short input")
	}
}
