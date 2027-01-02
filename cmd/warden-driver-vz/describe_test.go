package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/buildwarden/buildwarden/driver/drivercmd"
)

// versionFlag is what make build gives the linker with VERSION.
const versionFlag = "github.com/buildwarden/buildwarden-driver-vz/internal/vz.Version="

// A release's driver states the version make build is given. The linker ignores
// a flag that names no variable, so only a built driver shows it. A dev build's
// describe is internal/vz's TestCommandDescribes'.
func TestDescribeOfARelease(t *testing.T) {
	makefile, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(makefile), versionFlag+"$(VERSION)") {
		t.Errorf("make build does not set the version by %s", versionFlag)
	}
	program := filepath.Join(t.TempDir(), "warden-driver-vz")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", program, "-ldflags",
		"-X "+versionFlag+"1.0.0-dev.1", ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v %s", err, out)
	}
	out, err := exec.Command(program, "describe").Output()
	if err != nil {
		t.Fatal(err)
	}
	var described drivercmd.Statement
	if err := json.Unmarshal(out, &described); err != nil {
		t.Fatal(err)
	}
	if described.Version != "1.0.0-dev.1" {
		t.Errorf("version %q, want 1.0.0-dev.1", described.Version)
	}
}
