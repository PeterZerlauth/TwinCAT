package server

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
	"github.com/PeterZerlauth/Beckhoff/router"
)

// regTestNetId is the router NetId the fake-router tests stamp as
// SourceNetId on the registration response — the real router does the same
// with the NetId from its own config (router/register.go writeResponse).
var regTestNetId = ads.NetId{10, 11, 12, 13}

// fakeRouterRead reads one frame from the fake side of a pipe and reports
// it on the channel; the test goroutine asserts on the result.
type fakeFrame struct {
	hdr     ads.Header
	payload []byte
	err     error
}

// TestRegister checks the CmdRegisterPort request wire format and the
// success/rejection handling against a fake router (roadmap S5).
func TestRegister(t *testing.T) {
	tests := []struct {
		name string
		// respErrorCode/respResult model the router's dual-channel
		// status: the real router stamps both (writeResponse); either
		// channel alone must be honoured, the header code winning.
		respErrorCode uint32
		respResult    uint32
		wantErr       bool
		wantCode      uint32
	}{
		{
			name:       "success",
			respResult: 0,
			wantErr:    false,
		},
		{
			name:       "rejected via payload result",
			respResult: ads.ErrPortAlreadyInUse.Code,
			wantErr:    true,
			wantCode:   ads.ErrPortAlreadyInUse.Code,
		},
		{
			name:          "rejected via header error code",
			respErrorCode: ads.ErrPortAlreadyInUse.Code,
			respResult:    0,
			wantErr:       true,
			wantCode:      ads.ErrPortAlreadyInUse.Code,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewServer("REGTEST", 851)
			srvConn, fakeConn := net.Pipe()
			t.Cleanup(func() { srvConn.Close(); fakeConn.Close() })

			got := make(chan fakeFrame, 1)
			go func() {
				hdr, payload, err := ads.DecodeFrame(fakeConn)
				got <- fakeFrame{hdr, payload, err}
				if err != nil {
					return
				}
				resp := ads.Header{
					TargetNetId: hdr.SourceNetId,
					TargetPort:  hdr.SourcePort,
					SourceNetId: regTestNetId, // the router stamps its own NetId
					SourcePort:  hdr.TargetPort,
					CmdId:       hdr.CmdId,
					StateFlags:  ads.StateFlagResponse,
					ErrorCode:   tt.respErrorCode,
					InvokeId:    hdr.InvokeId,
					Length:      4,
				}
				fakeConn.Write(ads.EncodeFrame(resp, ads.ResultResponse{Result: tt.respResult}.Encode()))
			}()

			err := s.Register(srvConn)

			// The request frame must match the grounded wire contract.
			ff := <-got
			if ff.err != nil {
				t.Fatalf("fake router did not receive the request: %v", ff.err)
			}
			if ff.hdr.CmdId != ads.CmdRegisterPort {
				t.Errorf("CmdId = 0x%04X, want CmdRegisterPort", ff.hdr.CmdId)
			}
			if ff.hdr.StateFlags != ads.StateFlagRequest {
				t.Errorf("StateFlags = 0x%04X, want request", ff.hdr.StateFlags)
			}
			if ff.hdr.InvokeId == 0 {
				t.Error("InvokeId = 0, want non-zero (header contract)")
			}
			// The request's NetId field is informational and left zero:
			// the router binds local ports under its own NetId.
			wantPay := ads.RegisterPortRequest{Port: 851}.Encode()
			if string(ff.payload) != string(wantPay) {
				t.Errorf("payload = %x, want %x", ff.payload, wantPay)
			}

			if tt.wantErr {
				var ae *ads.Error
				if !errors.As(err, &ae) {
					t.Fatalf("Register err = %v, want *ads.Error 0x%X", err, tt.wantCode)
				}
				if ae.Code != tt.wantCode {
					t.Errorf("error code = 0x%X, want 0x%X", ae.Code, tt.wantCode)
				}
				// Failed registration changes nothing: the state stays
				// CONFIG and no router identity is learned (the port
				// comes from the constructor, not from Register).
				if st := s.State(); st.AdsState != ads.StateConfig {
					t.Errorf("state = %+v, want CONFIG after failed register", st)
				}
				if s.netId != (ads.NetId{}) {
					t.Errorf("netId = %v, want zero after failed register", s.netId)
				}
				return
			}
			if err != nil {
				t.Fatalf("Register: %v", err)
			}
			if st := s.State(); st.AdsState != ads.StateRun {
				t.Errorf("state = %+v, want RUN after register", st)
			}
			if s.netId != regTestNetId {
				t.Errorf("netId = %v, want %v", s.netId, regTestNetId)
			}
		})
	}
}

// TestRegisterWriteError verifies Register reports a dead connection
// instead of blocking or panicking.
func TestRegisterWriteError(t *testing.T) {
	s := NewServer("REGTEST", 851)
	srvConn, fakeConn := net.Pipe()
	fakeConn.Close()
	t.Cleanup(func() { srvConn.Close() })

	if err := s.Register(srvConn); err == nil {
		t.Fatal("Register on a closed conn: want error, got nil")
	}
	if st := s.State(); st.AdsState != ads.StateConfig {
		t.Errorf("state = %+v, want CONFIG after failed register", st)
	}
}

// TestRegisterNoResponse verifies Register reports a router that takes the
// request and closes without answering.
func TestRegisterNoResponse(t *testing.T) {
	s := NewServer("REGTEST", 851)
	srvConn, fakeConn := net.Pipe()
	t.Cleanup(func() { srvConn.Close(); fakeConn.Close() })

	go func() {
		_, _, _ = ads.DecodeFrame(fakeConn)
		fakeConn.Close()
	}()
	if err := s.Register(srvConn); err == nil {
		t.Fatal("Register with no response: want error, got nil")
	}
}

// TestRegisterNoPort verifies Register rejects a server constructed
// without an AMS port instead of sending a port-0 request (which at the
// router would mean "register a client", router R6).
func TestRegisterNoPort(t *testing.T) {
	s := NewServer("REGTEST", 0)
	srvConn, fakeConn := net.Pipe()
	t.Cleanup(func() { srvConn.Close(); fakeConn.Close() })

	if err := s.Register(srvConn); err == nil {
		t.Fatal("Register without a port: want error, got nil")
	}
}

// TestServeLoop feeds Serve request frames over a pipe and checks the
// response shapes, the ignoring of response frames, and the clean exit on
// conn close.
func TestServeLoop(t *testing.T) {
	s := testServer(t) // MAIN.nCounter = 42 (DINT, handle 1)
	srvConn, cliConn := net.Pipe()
	t.Cleanup(func() { srvConn.Close(); cliConn.Close() })

	done := make(chan error, 1)
	go func() { done <- s.Serve(srvConn) }()

	readReq := func(invokeID uint32) {
		h := reqHeader(ads.CmdRead) // target 1.2.3.4:851, source 10.11:30001
		h.InvokeId = invokeID
		payload := readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nCounter")...)
		h.Length = uint32(len(payload)) // EncodeFrame does not rewrite it (ads/frame.go);
		// without it DecodeFrame skips the frame as length-mismatched.
		cliConn.Write(ads.EncodeFrame(h, payload))
	}

	// 1. A request is answered with the swapped-header READ response.
	readReq(0x1234)
	hdr, payload, err := ads.DecodeFrame(cliConn)
	if err != nil {
		t.Fatalf("no response: %v", err)
	}
	if hdr.TargetNetId != (ads.NetId{0x0A, 0x0B}) || hdr.TargetPort != 30001 {
		t.Errorf("response target = %v:%d, want 10.11:30001", hdr.TargetNetId, hdr.TargetPort)
	}
	if hdr.SourcePort != 851 || hdr.CmdId != ads.CmdRead || hdr.InvokeId != 0x1234 ||
		hdr.StateFlags != ads.StateFlagResponse {
		t.Errorf("response header = %+v", hdr)
	}
	if len(payload) != 12 || u32At(payload, 0) != 0 || u32At(payload, 4) != 4 {
		t.Fatalf("payload = %x, want {0, 4, 42,0,0,0}", payload)
	}
	if got := payload[8:]; string(got) != string([]byte{42, 0, 0, 0}) {
		t.Errorf("data = %x, want 42 LE", got)
	}

	// 2. A response frame on the conn is ignored (the server sends no
	//    requests in v1) and the loop keeps serving.
	respFrame := ads.Header{
		CmdId: ads.CmdRead, StateFlags: ads.StateFlagResponse, InvokeId: 0x99,
		Length: 4,
	}
	cliConn.Write(ads.EncodeFrame(respFrame, []byte{0, 0, 0, 0}))
	readReq(0x4321)
	hdr, payload, err = ads.DecodeFrame(cliConn)
	if err != nil {
		t.Fatalf("no response after the ignored frame: %v", err)
	}
	if hdr.InvokeId != 0x4321 || len(payload) != 12 {
		t.Errorf("second response = %+v %x", hdr, payload)
	}

	// 3. Closing the conn ends Serve with io.EOF.
	cliConn.Close()
	if err := <-done; err != io.EOF {
		t.Errorf("Serve returned %v, want io.EOF", err)
	}
}

// TestRegisterAndServeThroughRouter is the S5 loop end to end against the
// real router: dial, register port 851, serve, and answer a client request
// that the router forwards to the registered conn.
func TestRegisterAndServeThroughRouter(t *testing.T) {
	r := router.NewRouterWithNetId(ads.NetId{0x0A, 0x0B, 0x0C, 0x0D}, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })

	s := testServer(t)
	srvConn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	srvConn.SetDeadline(time.Now().Add(10 * time.Second))
	t.Cleanup(func() { srvConn.Close() })

	// Register must finish before Serve starts: both read the same conn, and
	// a concurrent Serve would steal the router's registration response
	// (Serve ignores response frames, so Register would block until the
	// deadline). Hence the documented order: Register, then Serve.
	if err := s.Register(srvConn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if st := s.State(); st.AdsState != ads.StateRun {
		t.Errorf("state = %+v, want RUN", st)
	}

	done := make(chan error, 1)
	go func() { done <- s.Serve(srvConn) }()

	// A client conn asks the router for MAIN.nCounter on port 851.
	cliConn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	cliConn.SetDeadline(time.Now().Add(10 * time.Second))
	t.Cleanup(func() { cliConn.Close() })

	reqPayload := readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nCounter")...)
	req := ads.Header{
		TargetNetId: r.NetId(),
		TargetPort:  851,
		SourceNetId: r.NetId(),
		CmdId:       ads.CmdRead,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    7,
		Length:      uint32(len(reqPayload)), // EncodeFrame does not rewrite it (ads/frame.go)
	}
	if _, err := cliConn.Write(ads.EncodeFrame(req, reqPayload)); err != nil {
		t.Fatalf("write request: %v", err)
	}

	hdr, payload, err := ads.DecodeFrame(cliConn)
	if err != nil {
		t.Fatalf("no response through the router: %v", err)
	}
	if hdr.CmdId != ads.CmdRead || hdr.InvokeId != 7 || hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("response header = %+v", hdr)
	}
	if len(payload) != 12 || u32At(payload, 0) != 0 || u32At(payload, 4) != 4 {
		t.Fatalf("payload = %x, want {0, 4, 42,0,0,0}", payload)
	}
	if got := payload[8:]; string(got) != string([]byte{42, 0, 0, 0}) {
		t.Errorf("data = %x, want 42 LE", got)
	}

	// Closing the server conn ends Serve; the router releases port 851.
	srvConn.Close()
	if err := <-done; err == nil {
		t.Error("Serve returned nil after conn close, want the close error")
	}
}

// TestServeConcurrentGuard verifies S-H2: a second concurrent Serve on the
// same Server is rejected immediately instead of corrupting connW, and once
// the first Serve exits the Server can be served again on a new conn.
func TestServeConcurrentGuard(t *testing.T) {
	s := testServer(t)

	// First Serve: occupies connW.
	srvConn1, cliConn1 := net.Pipe()
	t.Cleanup(func() { srvConn1.Close(); cliConn1.Close() })
	done := make(chan error, 1)
	go func() { done <- s.Serve(srvConn1) }()

	// Wait until the first Serve has registered connW (poll, since Serve
	// sets it synchronously before reading).
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.notifyMu.Lock()
		set := s.connW != nil
		s.notifyMu.Unlock()
		if set {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first Serve never registered connW")
		}
		time.Sleep(time.Millisecond)
	}

	// Second concurrent Serve: rejected, and the rejection does not tear
	// anything down (connW stays, first Serve keeps running).
	srvConn2, cliConn2 := net.Pipe()
	t.Cleanup(func() { srvConn2.Close(); cliConn2.Close() })
	if err := s.Serve(srvConn2); err == nil {
		t.Fatal("concurrent Serve: want error, got nil")
	}
	s.notifyMu.Lock()
	stillSet := s.connW != nil
	s.notifyMu.Unlock()
	if !stillSet {
		t.Error("rejected Serve cleared connW")
	}
	select {
	case err := <-done:
		t.Fatalf("first Serve exited early: %v", err)
	default:
	}

	// First conn dies: Serve tears down; a fresh Serve on a new conn then
	// succeeds (sequential reuse).
	cliConn1.Close()
	if err := <-done; err != io.EOF {
		t.Fatalf("first Serve err = %v, want io.EOF", err)
	}
	srvConn3, cliConn3 := net.Pipe()
	t.Cleanup(func() { srvConn3.Close(); cliConn3.Close() })
	done3 := make(chan error, 1)
	go func() { done3 <- s.Serve(srvConn3) }()

	// Prove the third Serve is live: a READ over cliConn3 is answered.
	reqPayload := readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.nCounter")...)
	req := reqHeader(ads.CmdRead)
	req.Length = uint32(len(reqPayload))
	if _, err := cliConn3.Write(ads.EncodeFrame(req, reqPayload)); err != nil {
		t.Fatalf("write request: %v", err)
	}
	hdr, payload, err := ads.DecodeFrame(cliConn3)
	if err != nil {
		t.Fatalf("no response from reused Serve: %v", err)
	}
	if hdr.CmdId != ads.CmdRead || hdr.StateFlags != ads.StateFlagResponse ||
		len(payload) != 12 {
		t.Fatalf("response = %+v %x", hdr, payload)
	}
	cliConn3.Close()
	<-done3
}
