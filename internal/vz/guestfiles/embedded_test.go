//go:build guestfiles

package guestfiles

import (
	"bytes"
	"debug/buildinfo"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const kitModule = "github.com/buildwarden/buildwarden"

// What make assets made is what the image needs: warden-io, built from the
// kit pin for the macOS guest, whatever host or GOOS make ran with. CI runs
// it on Linux, which can make the file but not run it.
func TestEmbedded(t *testing.T) {
	data, err := WardenIO()
	if err != nil {
		t.Fatal(err)
	}
	info, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]string{}
	for _, s := range info.Settings {
		set[s.Key] = s.Value
	}
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Version}}", kitModule).Output()
	if err != nil {
		t.Fatalf("reading the kit pin: %v", err)
	}
	pin := strings.TrimSpace(string(out))
	if info.Path != kitModule+"/cmd/warden-io" || info.Main.Version != pin ||
		set["GOOS"] != "darwin" || set["GOARCH"] != "arm64" || set["CGO_ENABLED"] != "0" {
		t.Errorf("warden-io is %s %s for %s/%s with cgo %q, want the pin %s for "+
			"darwin/arm64 without cgo", info.Path, info.Main.Version, set["GOOS"],
			set["GOARCH"], set["CGO_ENABLED"], pin)
	}
}

// macOS runs the file as the driver holds it, which its signature decides on
// an Apple Silicon Mac and stripping it must not have broken. Only a Mac can
// tell, and this needs no sudo, unlike installing it in an image.
func TestEmbeddedRunsOnAMac(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("only an Apple Silicon Mac runs it")
	}
	data, err := WardenIO()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "warden-io")
	if err := os.WriteFile(p, data, 0o755); err != nil {
		t.Fatal(err)
	}
	// With no command it prints its usage and exits 1.
	out, err := exec.Command(p).CombinedOutput()
	if !strings.HasPrefix(string(out), "Usage: warden-io ") {
		t.Errorf("warden-io printed %q, %v", out, err)
	}
}
