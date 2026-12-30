package ads_test

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestControlPayloadRoundTrips round-trips payloads.
func TestControlPayloadRoundTrips(t *testing.T) {
	netId := ads.NetId{192, 168, 1, 20, 1, 1}

	t.Run("ads.OpenPortRequest", func(t *testing.T) {
		got, err := ads.ParseOpenPortRequest(ads.OpenPortRequest{NetId: netId}.Encode())
		if err != nil || got.NetId != netId {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("ads.OpenPortResponse", func(t *testing.T) {
		got, err := ads.ParseOpenPortResponse(ads.OpenPortResponse{Result: 0, Port: 30007}.Encode())
		if err != nil || got.Result != 0 || got.Port != 30007 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("ads.ClosePortRequest", func(t *testing.T) {
		got, err := ads.ParseClosePortRequest(ads.ClosePortRequest{Port: 30007}.Encode())
		if err != nil || got.Port != 30007 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("ads.ResultResponse", func(t *testing.T) {
		got, err := ads.ParseResultResponse(ads.ResultResponse{Result: 0x0506}.Encode())
		if err != nil || got.Result != 0x0506 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})

	t.Run("ads.RegisterPortRequest", func(t *testing.T) {
		got, err := ads.ParseRegisterPortRequest(ads.RegisterPortRequest{NetId: netId, Port: 851}.Encode())
		if err != nil || got.NetId != netId || got.Port != 851 {
			t.Fatalf("round-trip = %+v, %v", got, err)
		}
	})
}

// TestControlPayloadShortInput rejects short input.
func TestControlPayloadShortInput(t *testing.T) {
	if _, err := ads.ParseOpenPortRequest([]byte{1, 2}); err == nil {
		t.Fatal("ParseOpenPortRequest: want error on short input")
	}
	if _, err := ads.ParseOpenPortResponse([]byte{1, 2, 3}); err == nil {
		t.Fatal("ParseOpenPortResponse: want error on short input")
	}
	if _, err := ads.ParseClosePortRequest([]byte{1}); err == nil {
		t.Fatal("ParseClosePortRequest: want error on short input")
	}
	if _, err := ads.ParseResultResponse([]byte{1, 2}); err == nil {
		t.Fatal("ParseResultResponse: want error on short input")
	}
	if _, err := ads.ParseRegisterPortRequest([]byte{1, 2, 3}); err == nil {
		t.Fatal("ParseRegisterPortRequest: want error on short input")
	}
}
