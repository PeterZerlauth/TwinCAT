package server

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// BenchmarkHandleFrameRead measures allocation rate for CmdRead operations.
func BenchmarkHandleFrameRead(b *testing.B) {
	name := []byte("MAIN.nCounter")
	payload := readPayload(ads.IGrpSymValByName, 0, 4, name...)
	for i := 0; i < b.N; i++ {
		s := NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdRead), payload)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s // prevent unused variable error if needed
	}
}

// BenchmarkHandleFrameWrite measures allocation rate for CmdWrite operations.
func BenchmarkHandleFrameWrite(b *testing.B) {
	payload := readPayload(ads.IGrpSymValByHnd, 1, 4, 42, 0, 0, 0)
	for i := 0; i < b.N; i++ {
		s := NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdWrite), payload)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}

// BenchmarkHandleFrameReadWrite measures allocation rate for CmdReadWrite operations.
func BenchmarkHandleFrameReadWrite(b *testing.B) {
	name := []byte("MAIN.nCounter")
	payload := rwPayload(ads.IGrpSymValByName, 0, 4, append(name, 0)...)
	for i := 0; i < b.N; i++ {
		s := NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdReadWrite), payload)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}

// BenchmarkHandleFrameReadDeviceInfo measures allocation rate for device info.
func BenchmarkHandleFrameReadDeviceInfo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		s := NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdReadDeviceInfo), nil)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}

// BenchmarkHandleFrameReadState measures allocation rate for read state.
func BenchmarkHandleFrameReadState(b *testing.B) {
	for i := 0; i < b.N; i++ {
		s := NewServer("BENCHMARK", 851)
		_ = s.SetState(ads.StateRun, 0)
		_, _, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdReadState), nil)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}
