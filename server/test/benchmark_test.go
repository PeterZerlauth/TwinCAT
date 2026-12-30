package server_test

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
)

// BenchmarkHandleFrameRead measures CmdRead.
func BenchmarkHandleFrameRead(b *testing.B) {
	name := []byte("MAIN.nCounter")
	payload := readPayload(ads.IGrpSymValByName, 0, 4, name...)
	for i := 0; i < b.N; i++ {
		s := server.NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdRead), payload)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s // prevent unused variable error if needed
	}
}

// BenchmarkHandleFrameWrite measures CmdWrite.
func BenchmarkHandleFrameWrite(b *testing.B) {
	payload := readPayload(ads.IGrpSymValByHnd, 1, 4, 42, 0, 0, 0)
	for i := 0; i < b.N; i++ {
		s := server.NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdWrite), payload)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}

// BenchmarkHandleFrameReadWrite measures RW.
func BenchmarkHandleFrameReadWrite(b *testing.B) {
	name := []byte("MAIN.nCounter")
	payload := rwPayload(ads.IGrpSymValByName, 0, 4, append(name, 0)...)
	for i := 0; i < b.N; i++ {
		s := server.NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdReadWrite), payload)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}

// BenchmarkHandleFrameReadDeviceInfo measures info.
func BenchmarkHandleFrameReadDeviceInfo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		s := server.NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdReadDeviceInfo), nil)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}

// BenchmarkHandleFrameReadState measures state.
func BenchmarkHandleFrameReadState(b *testing.B) {
	for i := 0; i < b.N; i++ {
		s := server.NewServer("BENCHMARK", 851)
		_ = s.SetState(ads.StateRun, 0)
		_, _, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdReadState), nil)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}

// BenchmarkHandleFrameWriteControl measures CmdWriteControl.
func BenchmarkHandleFrameWriteControl(b *testing.B) {
	wr := ads.WriteControlRequest{AdsState: ads.StateRun, DevState: 0}.Encode()
	for i := 0; i < b.N; i++ {
		s := server.NewServer("BENCHMARK", 851)
		_, _, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdWriteControl), wr)
		if err != nil {
			b.Fatalf("HandleFrame: %v", err)
		}
		_ = s
	}
}
