package realtc

import (
	"os/exec"
	"testing"
)

// TestRealTCHarnessCompiles: the hardware-gated test
// files (-tags realtc) must keep compiling; no PLC
// hardware is needed for this check.
func TestRealTCHarnessCompiles(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not available")
	}
	cmd := exec.Command(goTool, "vet", "-tags", "realtc", ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go vet -tags realtc failed: %v\n%s", err, out)
	}
}
