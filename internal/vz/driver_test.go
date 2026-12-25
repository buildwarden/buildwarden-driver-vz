package vz

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/relaysource"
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

// The build VM lists no socket device, so the virtual Mac platform's own
// virtio socket (106b:1a0d in the guest) reaches no process on the Mac:
// Virtualization.framework connects a guest's VM socket to the Mac only
// through a socket device the VM's configuration lists
// (VZVirtioSocketDeviceConfiguration), which a process on the Mac then
// listens or connects on (docs/guide.md, "The build link"; q5). Pinned at
// both ends: what the build can ask of the VM constructor has no field for
// a socket device, and the constructor (vz_create_macos_vm) configures none.
func TestBuildVMHasNoSocketDevice(t *testing.T) {
	var fields []string
	for f := range reflect.TypeFor[macOSVMConfig]().Fields() {
		fields = append(fields, f.Name)
	}
	want := []string{"CPUs", "MemoryMB", "DiskImagePath", "AuxStoragePath",
		"HardwareModelPath", "MachineIDPath", "SharedDirPath", "SharedDirTag",
		"FileHandleSocketFD", "AttachNAT"}
	if !slices.Equal(fields, want) {
		t.Errorf("macOSVMConfig has the fields %v, want %v: a new one may add a "+
			"device to the build VM; judge it against the build link's class, "+
			"then update this test", fields, want)
	}

	body := constructor(t, "vz_create_macos_vm")
	// What the constructor does configure, so the test fails if it is moved
	// rather than passing on a body it no longer reads.
	for _, does := range []string{"config.storageDevices", "config.networkDevices",
		"VZMacPlatformConfiguration"} {
		if !strings.Contains(body, does) {
			t.Fatalf("vz_create_macos_vm no longer sets %s: re-read what it configures", does)
		}
	}
	for _, socket := range []string{"socketDevices", "VZVirtioSocketDevice",
		"VZVirtioSocketListener"} {
		if strings.Contains(body, socket) {
			t.Errorf("vz_create_macos_vm names %s: the build VM must list no socket "+
				"device (docs/guide.md, \"The build link\")", socket)
		}
	}
}

// constructor is the body of the function name in the bindings' Objective-C
// half, which only a Mac compiles.
func constructor(t *testing.T, name string) string {
	t.Helper()
	src, err := os.ReadFile("vz_darwin_arm64.m")
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(src), "vz_result "+name+"(")
	if !ok {
		t.Fatalf("vz_darwin_arm64.m has no %s", name)
	}
	body, _, ok = strings.Cut(body, "\n}\n")
	if !ok {
		t.Fatalf("%s has no end", name)
	}
	return body
}

// The relay VM is what a linux-vm/v1 host gives it (docs/guide.md, "The build
// link"): the release's two files, a command line of three words, the build
// link's NIC and then one on the NAT, an entropy source and a console; no
// disk, shared directory, socket device, display or balloon. Pinned at both
// ends, as for the build VM: what the driver can ask of the constructor, and
// what the constructor configures.
func TestRelayVMDevices(t *testing.T) {
	got := relayVMConfig(relayBoot{kernel: "/w/vmlinuz", initrd: "/w/initramfs",
		token: "tok", size: relaysource.VMSize{MemoryMiB: 512, CPUs: 3}}, 7, 9)
	want := linuxVMConfig{CPUs: 3, MemoryMB: 512, KernelPath: "/w/vmlinuz",
		InitrdPath: "/w/initramfs",
		Cmdline:    "console=hvc0 panic=-1 warden.claim_token=tok",
		LinkFD:     7, ConsoleFD: 9}
	if got != want {
		t.Errorf("the relay VM's configuration is\n%+v\nwant\n%+v", got, want)
	}

	var fields []string
	for f := range reflect.TypeFor[linuxVMConfig]().Fields() {
		fields = append(fields, f.Name)
	}
	if want := []string{"CPUs", "MemoryMB", "KernelPath", "InitrdPath", "Cmdline",
		"LinkFD", "ConsoleFD"}; !slices.Equal(fields, want) {
		t.Errorf("linuxVMConfig has the fields %v, want %v: a new one may add a "+
			"device to the relay VM", fields, want)
	}

	var set []string
	for _, m := range regexp.MustCompile(`(?m)^\s*config\.(\w+) = (.*)$`).
		FindAllStringSubmatch(constructor(t, "vz_create_linux_vm"), -1) {
		set = append(set, m[1]+" = "+m[2])
	}
	if want := []string{"CPUCount = cpus;", "memorySize = memory_bytes;",
		"bootLoader = bootLoader;",
		"networkDevices = @[make_file_handle_net(link_fd), make_nat_net()];",
		"serialPorts = @[serial];", "entropyDevices = @[entropy];"}; !slices.Equal(set, want) {
		t.Errorf("vz_create_linux_vm sets\n%s\nwant\n%s", strings.Join(set, "\n"),
			strings.Join(want, "\n"))
	}
}
