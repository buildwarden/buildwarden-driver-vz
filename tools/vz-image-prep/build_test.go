package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The image tooling is built by hand, file by file, for a Mac. Its build tags
// keep it out of every other build and lint here, so only this test sees a
// change to go.mod or to the driver that breaks one.
func TestImageToolingBuilds(t *testing.T) {
	for _, file := range []string{"netfwd.go", "personalize.go", "uv-build-test.go"} {
		cmd := exec.Command("go", "build", "-o", filepath.Join(t.TempDir(), "tool"), file)
		cmd.Env = append(os.Environ(), "GOOS=darwin", "GOARCH=arm64", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", file, err, out)
		}
	}
}
