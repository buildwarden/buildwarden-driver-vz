package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	driverconformance "github.com/buildwarden/buildwarden/conformance/driver"
)

// The driver contract's static tier, at the kit's pin, passes against the vz
// driver built for the host (TEST-05): off an Apple Silicon Mac that is the
// build with the stand-ins for its bindings, and on one a build that is not
// signed, so every probe of a command that checks the platform is a fixable
// error, and nothing is created. The driver is built with the toolchain that
// runs the test (TEST-01).
func TestStaticVZ(t *testing.T) {
	t.Parallel()
	driverPath := filepath.Join(t.TempDir(), "warden-driver-vz")
	if runtime.GOOS == "windows" {
		driverPath += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", driverPath, ".").
		CombinedOutput(); err != nil {
		t.Fatalf("building the driver: %v\n%s", err, out)
	}
	s, err := driverconformance.New(driverPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, r := range s.Static() {
		if r.Failure != "" {
			t.Errorf("%s (%s): %s", r.Check, strings.Join(r.Requirements, ", "),
				r.Failure)
		}
	}
}
