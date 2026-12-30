package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kardianos/service"
)

// fakeService is an in-memory service.Service for the
// lifecycle tests; it captures service-manager log lines.
type fakeService struct {
	infos []string
}

func (f *fakeService) Run() error                                    { return nil }
func (f *fakeService) Start() error                                  { return nil }
func (f *fakeService) Stop() error                                   { return nil }
func (f *fakeService) Restart() error                                { return nil }
func (f *fakeService) Install() error                                { return nil }
func (f *fakeService) Uninstall() error                              { return nil }
func (f *fakeService) Logger(_ chan<- error) (service.Logger, error) { return f, nil }
func (f *fakeService) SystemLogger(_ chan<- error) (service.Logger, error) {
	return f, nil
}
func (f *fakeService) String() string   { return serviceName }
func (f *fakeService) Platform() string { return "fake" }
func (f *fakeService) Status() (service.Status, error) {
	var s service.Status
	return s, nil
}

func (f *fakeService) Error(_ ...any) error              { return nil }
func (f *fakeService) Warning(_ ...any) error            { return nil }
func (f *fakeService) Info(_ ...any) error               { return nil }
func (f *fakeService) Errorf(_ string, _ ...any) error   { return nil }
func (f *fakeService) Warningf(_ string, _ ...any) error { return nil }
func (f *fakeService) Infof(format string, args ...any) error {
	f.infos = append(f.infos, fmt.Sprintf(format, args...))
	return nil
}

// probePort reserves a free port on the given network
// ("tcp" or "udp") and releases it for reuse.
func probePort(t *testing.T, network string) int {
	t.Helper()
	if network == "udp" {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("probe udp port: %v", err)
		}
		port := splitPort(t, c.LocalAddr().String())
		_ = c.Close()
		return port
	}
	ln, err := net.Listen(network, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe %s port: %v", network, err)
	}
	port := splitPort(t, ln.Addr().String())
	_ = ln.Close()
	return port
}

// splitPort extracts the numeric port from a host:port
// address string.
func splitPort(t *testing.T, addr string) int {
	t.Helper()
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("probe address %q: %v", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("probe port %q: %v", portStr, err)
	}
	return port
}

// writeServiceConfig writes a router config with the
// given ports and a valid non-loopback NetId.
func writeServiceConfig(t *testing.T, dir string, tcpPort, udpPort int) string {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	cfg := fmt.Sprintf(`{"AmsRouter":{"NetId":"192.168.200.1.1.1",`+
		`"TcpPort":%d,"UdpPort":%d}}`, tcpPort, udpPort)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// checkServiceServing proves the router answers on both
// ports and told the service manager about it.
func checkServiceServing(t *testing.T, tcpPort, udpPort int,
	p *serviceProgram, fs *fakeService,
) {
	t.Helper()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tcpPort))
	if err != nil {
		t.Fatalf("router not serving on %d: %v", tcpPort, err)
	}
	_ = conn.Close()
	if got, want := p.r.UDPListenAddress(), fmt.Sprintf(":%d", udpPort); got != want {
		t.Errorf("UDPListenAddress = %q, want %q", got, want)
	}
	var logged bool
	for _, m := range fs.infos {
		if strings.Contains(m, "listening") {
			logged = true
		}
	}
	if !logged {
		t.Errorf("service log lacks the listening line: %v", fs.infos)
	}
}

// checkServicePortsReleased proves both listeners are
// gone: a fresh bind on each port must succeed.
func checkServicePortsReleased(t *testing.T, tcpPort, udpPort int) {
	t.Helper()
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", tcpPort))
	if err != nil {
		t.Errorf("TCP port %d still bound after Stop: %v", tcpPort, err)
		return
	}
	_ = ln.Close()
	ln6, err := net.ListenPacket("udp", fmt.Sprintf(":%d", udpPort))
	if err != nil {
		t.Errorf("UDP port %d still bound after Stop: %v", udpPort, err)
		return
	}
	_ = ln6.Close()
}

// TestServiceProgramLifecycle: Start launches the router
// under the service contract; Stop shuts it down and
// releases both ports.
func TestServiceProgramLifecycle(t *testing.T) {
	tcpPort := probePort(t, "tcp")
	udpPort := probePort(t, "udp")
	path := writeServiceConfig(t, t.TempDir(), tcpPort, udpPort)

	p := &serviceProgram{configPath: path}
	fs := &fakeService{}
	if err := p.Start(fs); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(fs) })
	if p.r == nil {
		t.Fatal("Start left no running router")
	}
	checkServiceServing(t, tcpPort, udpPort, p, fs)

	var cfgLogged bool
	for _, m := range fs.infos {
		if strings.Contains(m, path) {
			cfgLogged = true
		}
	}
	if !cfgLogged {
		t.Errorf("service log lacks the config line: %v", fs.infos)
	}

	if err := p.Stop(fs); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if p.r != nil {
		t.Fatal("Stop left the router reference set")
	}
	checkServicePortsReleased(t, tcpPort, udpPort)
}

// TestServiceProgramStopWithoutStart: Stop on a program
// that never started is a no-op, not an error.
func TestServiceProgramStopWithoutStart(t *testing.T) {
	p := &serviceProgram{}
	if err := p.Stop(&fakeService{}); err != nil {
		t.Errorf("Stop without Start = %v, want nil", err)
	}
}

// TestServiceProgramStartBadConfig: a corrupt config file
// fails Start before any port is bound.
func TestServiceProgramStartBadConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &serviceProgram{configPath: path}
	if err := p.Start(&fakeService{}); err == nil {
		t.Fatal("Start with corrupt config = nil, want error")
	}
}
