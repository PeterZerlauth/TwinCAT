//go:build cxx

// Tier C adstool E2E (tag: cxx): dc-diag, ecat and
// pciscan against the server's synthetic services. Run:
// go test -tags cxx -count=1 ./internal/integration/adstool/
package integration

import (
	"strings"
	"testing"
)

// TestTierCDcDiag: the dc-diag commands succeed against
// the synthetic stat group — activate/deactivate/clear
// exit 0 silently, print shows a zeroed deviation table.
// A real device may refuse print (0x6) until activated;
// the synthetic group always prints (see ads/roadmap.md).
func TestTierCDcDiag(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	for _, cmd := range []string{"activate", "deactivate", "clear"} {
		out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
			"dc-diag", cmd)
		if err != nil {
			t.Errorf("dc-diag %s: %v\n%s", cmd, err, errs)
			continue
		}
		if s := strings.TrimSpace(out); s != "" {
			t.Errorf("dc-diag %s stdout = %q, want empty", cmd, s)
		}
	}

	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"dc-diag", "print")
	if err != nil {
		t.Fatalf("dc-diag print: %v\n%s", err, errs)
	}
	// The zeroed stat table: header, ten rows, sum row.
	want := "Deviation < | Count (neg) | Count (pos)\n" +
		"1 | 0 | 0\n" +
		"2 | 0 | 0\n" +
		"5 | 0 | 0\n" +
		"10 | 0 | 0\n" +
		"20 | 0 | 0\n" +
		"50 | 0 | 0\n" +
		"100 | 0 | 0\n" +
		"200 | 0 | 0\n" +
		"500 | 0 | 0\n" +
		"\u221e | 0 | 0\n" +
		"Sum | 0 | 0"
	if got := strings.TrimSpace(out); got != want {
		t.Errorf("dc-diag print =\n%q\nwant\n%q", got, want)
	}
}

// TestTierCEcat: with no EtherCAT masters or slaves the
// list commands print nothing and exit 0.
func TestTierCEcat(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	for _, cmd := range []string{"list-masters", "list-slaves"} {
		out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
			"ecat", cmd)
		if err != nil {
			t.Errorf("ecat %s: %v\n%s", cmd, err, errs)
			continue
		}
		if s := strings.TrimSpace(out); s != "" {
			t.Errorf("ecat %s stdout = %q, want empty", cmd, s)
		}
	}
}

// TestTierCPciScan: the PCI scan finds no devices and
// reports the zero count with exit 0.
func TestTierCPciScan(t *testing.T) {
	bin := adstoolBin(t)
	gw, target, _ := startCmdStack(t, nil)

	// 4660 fits in u32, so adstool shifts it into the
	// vendor position of the search request.
	out, errs, err := runAdstool(t, bin, target, "--gw="+gw,
		"pciscan", "4660")
	if err != nil {
		t.Fatalf("pciscan: %v\n%s", err, errs)
	}
	if s := strings.TrimSpace(out); s != "PCI devices found: 0" {
		t.Errorf("pciscan stdout = %q, want %q", s, "PCI devices found: 0")
	}
	if strings.Contains(errs, "0x702") || strings.Contains(errs, "1794") {
		t.Errorf("pciscan: unexpected ErrInvalidGroup on stderr:\n%s", errs)
	}
}
