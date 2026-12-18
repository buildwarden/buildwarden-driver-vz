package vz

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/buildwarden/buildwarden/driver"
)

// A build with no prepared image must fail at once, naming the prepare
// command, rather than starting a multi-GB restore it cannot finish.
func TestResolveImageWithoutPreparedImageIsFixable(t *testing.T) {
	d := &Driver{Cache: &ImageCache{CacheDir: t.TempDir()}}
	_, err := d.resolveImage("")
	var fe *driver.FixableError
	if !errors.As(err, &fe) {
		t.Fatalf("resolveImage = %v, want a FixableError", err)
	}
	if !strings.Contains(fe.Fix, PrepareCommand) {
		t.Errorf("fix %q does not name %q", fe.Fix, PrepareCommand)
	}
}

func TestResolveImageMissingPathIsFixable(t *testing.T) {
	d := &Driver{Cache: &ImageCache{CacheDir: t.TempDir()}}
	_, err := d.resolveImage("/no/such/disk.img")
	var fe *driver.FixableError
	if !errors.As(err, &fe) {
		t.Fatalf("resolveImage = %v, want a FixableError", err)
	}
}

func TestRequireRoot(t *testing.T) {
	err := RequireRoot()
	if os.Geteuid() == 0 {
		if err != nil {
			t.Fatalf("RequireRoot as root = %v", err)
		}
		return
	}
	var fe *driver.FixableError
	if !errors.As(err, &fe) || !strings.Contains(fe.Fix, "sudo") {
		t.Fatalf("RequireRoot = %v, want a FixableError telling the user to use sudo", err)
	}
}

func TestDefaultCacheDirIgnoresSudoUserWhenNotRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	t.Setenv("SUDO_USER", "someone-else")
	home, _ := os.UserHomeDir()
	if got := DefaultCacheDir(); !strings.HasPrefix(got, home) {
		t.Errorf("DefaultCacheDir() = %s, want it under %s", got, home)
	}
}

// Building the driver value does no host work: the image cache is resolved
// only when the driver first needs it (K1 task 9).
func TestNewDoesNoHostLookup(t *testing.T) {
	if d := New(); d.Cache != nil {
		t.Fatalf("New() resolved the image cache %+v", d.Cache)
	}
	t.Setenv("HOME", t.TempDir())
	d := New()
	if got, want := d.cache().CacheDir, DefaultCacheDir(); got != want {
		t.Errorf("cache dir %s, want the default %s", got, want)
	}
}

// What a build asks of the VM constructor, on which the build link's class
// rests (docs/guide.md, "The build link"): its own clones of the disk and
// the NVRAM in its work directory, the image's platform files, which no
// build writes, and the build's end of its socket pair; no shared directory
// and no NAT. Image prepare shares the constructor and asks for NAT.
func TestBuildVMConfig(t *testing.T) {
	imgDir, workDir := t.TempDir(), t.TempDir()
	diskImage := filepath.Join(imgDir, "disk.img")
	for _, f := range []string{diskImage, filepath.Join(imgDir, "aux-storage")} {
		if err := os.WriteFile(f, []byte(filepath.Base(f)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// As Run does: the clones, then the VM of them on the build's end.
	disk, aux, err := cloneBuildDisks(workDir, diskImage)
	if err != nil {
		t.Fatal(err)
	}
	got := buildVMConfig(disk, aux, filepath.Dir(diskImage), 7, 4, 8192)
	want := macOSVMConfig{
		CPUs:               4,
		MemoryMB:           8192,
		DiskImagePath:      filepath.Join(workDir, "build-disk.img"),
		AuxStoragePath:     filepath.Join(workDir, "aux-storage"),
		HardwareModelPath:  filepath.Join(imgDir, "hardware-model"),
		MachineIDPath:      filepath.Join(imgDir, "machine-id"),
		FileHandleSocketFD: 7,
	}
	if got != want {
		t.Fatalf("the build VM's configuration is\n%+v\nwant\n%+v", got, want)
	}
	for clone, from := range map[string]string{disk: "disk.img", aux: "aux-storage"} {
		if b, err := os.ReadFile(clone); err != nil || string(b) != from {
			t.Errorf("%s is not a clone of the image's %s: %q, %v", clone, from, b, err)
		}
	}
}
