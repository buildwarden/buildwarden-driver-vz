package vz

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/buildwarden/buildwarden-driver-vz/internal/vz/guestfiles"
	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/drivercmd"
	"github.com/buildwarden/buildwarden/driver/relaysource"
)

// Driver is the vz driver, on Apple's Virtualization.framework for
// macOS/arm64 targets.
//
// Architecture (relay VM + build VM):
//
//	Host (orchestrator)
//	├── Makes the build link (a socket pair)
//	├── Boots the Relay VM (a relay release's Linux VM) and claims it
//	│   ├── First interface: its end of the pair → Build VM
//	│   └── Second interface: Virtualization.framework's NAT → internet
//	├── Boots Build VM (macOS from IPSW)
//	│   └── Single interface → its end of the pair → Relay VM (sole gateway)
//	└── Waits for build completion; outputs arrive through the collector
//
// Network isolation is topological: the build VM's only network path is
// through the relay VM. No iptables, no vmnet needed.
type Driver struct {
	// Cache is the image cache; nil is the default cache directory's.
	Cache *ImageCache
	// Verbose echoes the relay VM's console to stderr as well as relay.log.
	Verbose bool
	// relay is the relay a build runs and its VM's size.
	relay relayChoice
	// procs is the process table the state file is written from; nil is the
	// host's.
	procs *processes
}

// New returns a Driver whose image cache is the default cache directory's.
// It does no host work: the directory is resolved when the driver first
// needs it.
func New() *Driver { return &Driver{} }

// cache is the driver's image cache, the default cache directory's unless
// one was set.
func (d *Driver) cache() *ImageCache {
	if d.Cache == nil {
		d.Cache = &ImageCache{CacheDir: defaultCacheDir()}
	}
	return d.Cache
}

// Preflight is the vz driver's probe: the platform and the driver's own build,
// the relay VM's size (checkHost), and, for a base image that needs no
// restore, the image, its link stamp, the host link and the relay's resolvers
// (which replace req.DNS). An IPSW URL is restored, and so checked, only by Run. It fails
// with a fixable platform error on any host but macOS/arm64, and on
// macOS/arm64 when the driver was built without the Virtualization.framework
// bindings (cgo) or its guest files, or lacks the virtualization entitlement
// (see checkPlatform).
func (d *Driver) Preflight(req *driver.BuildRequest) error {
	if err := d.checkHost(); err != nil {
		return err
	}
	if strings.Contains(req.Image, "://") {
		return nil
	}
	diskImage, err := d.resolveImage(req.Image)
	if err != nil {
		return fmt.Errorf("resolving image: %w", err)
	}
	return checkRequest(diskImage, d.cache(), req)
}

// checkPlatform's three checks, in its order; tests replace them.
var (
	platformCheck = func() error {
		return platformError(runtime.GOOS, runtime.GOARCH, hasBindings)
	}
	// wardenIO is the warden-io the driver embeds, and the only place the
	// driver takes it from (guestfiles).
	wardenIO       = guestfiles.WardenIO
	signatureCheck = checkSignature
)

// checkHost checks what every build needs of this Mac: the platform, and a
// relay VM's size it can give, of which the release's own figure is judged
// once the release is here (relayChoice.size).
func (d *Driver) checkHost() error {
	if err := checkPlatform(); err != nil {
		return err
	}
	_, err := d.relay.size(nil)
	return err
}

// Run is the vz driver's run of one build (specs/driver-contract/v1.md, The
// build): it gets the relay release, boots its Linux VM with the claim token
// and reports it through host, with guest darwin. Once warden has claimed it, Run
// makes its certificate trusted in the build's clone of the disk, boots the macOS
// build VM from the clone with the relay VM as its only network path, and stops
// both when host.Wait returns. Its work directory is named from the
// build ID; the relay VM's console is relay.log in the diagnostics directory.
// Under --keep-vms it leaves the work directory, with the disk clones, and
// returns it as kept. It saves the state file, which reap works from, after
// its checks and before it creates anything (newWorkDir).
func (d *Driver) Run(ctx context.Context, req *driver.BuildRequest, start *driver.Start,
	host driver.Host) (kept []string, err error) {
	if err := d.checkHost(); err != nil {
		return nil, err
	}
	// The base image is checked first: without one nothing else can run.
	diskImage, err := d.resolveImage(req.Image)
	if err != nil {
		return nil, fmt.Errorf("resolving image: %w", err)
	}
	if err := checkRequest(diskImage, d.cache(), req); err != nil {
		return nil, err
	}

	workDir, err := d.newWorkDir(req, start)
	if err != nil {
		return nil, err
	}
	defer removeWorkDir(req, workDir)
	if req.KeepVMs {
		kept = []string{workDir}
	}

	// macOS guests run a shell script: warden dropped the Containerfile
	// before it staged this one.
	env, err := describeBuild(d.cache().LayerCache(), diskImage, req.BuildScript)
	if err != nil {
		return kept, fmt.Errorf("describing build environment: %w", err)
	}

	buildDisk, buildAux, err := cloneBuildDisks(workDir, diskImage)
	if err != nil {
		return kept, err
	}

	rel, err := d.relay.get(ctx, workDir, status)
	if err != nil {
		return kept, err
	}
	size, err := d.relay.size(rel)
	if err != nil {
		return kept, err
	}

	// The build link, whose two ends are the two VMs' network devices, and
	// which closes once both have stopped.
	vnet, err := NewVirtualNetwork(req.Link())
	if err != nil {
		return kept, fmt.Errorf("creating virtual network: %w", err)
	}
	defer func() { _ = vnet.Close() }()

	cert := certificateIn(start.DiagnosticsDir)
	relayStep := func() (func(), error) {
		relay, err := d.startRelay(ctx, host, req, relayBoot{
			kernel: rel.Files[relaysource.RelayKernel].Path,
			initrd: rel.Files[relaysource.RelayInitramfs].Path,
			size:   size, logDir: start.DiagnosticsDir, token: start.ClaimToken,
			env: env}, vnet)
		if err != nil {
			return nil, err
		}
		return relay.stop, nil
	}
	trustStep := func() error {
		certificate, err := cert.read()
		if err != nil {
			return err
		}
		return trustRelay(buildDisk, workDir, certificate)
	}
	// Boot Build VM: macOS with single network interface (socketpair to the
	// relay VM). No shared directory — all communication goes through the
	// relay HTTP API. Platform state files (hardware-model, machine-id,
	// aux-storage) live alongside the original disk image, not the COW clone.
	buildStep := func() (func(), error) {
		buildVM, err := bootMacOSVM(buildVMConfig(buildDisk, buildAux,
			filepath.Dir(diskImage), vnet.BuildSocketFD,
			driver.OrDefault(req.CPUs, 4), driver.OrDefault(req.MemoryMB, 8192)))
		if err != nil {
			return nil, bootError(err)
		}
		return func() { _ = buildVM.Stop() }, nil
	}
	return kept, runVMs(ctx, host, relayStep, trustStep, buildStep)
}

// removeWorkDir removes the build's work directory, unless the build is kept or the
// clone in it is still attached to the Mac: nothing is deleted through its volumes,
// and the error of trustRelay has said what is attached.
func removeWorkDir(req *driver.BuildRequest, workDir string) {
	if _, err := os.Lstat(filepath.Join(workDir, mountDir)); err == nil && !req.KeepVMs {
		status("leaving the work directory " + workDir + ", whose disk is still " +
			"attached: detach the disk, then remove it")
		return
	}
	driver.RemoveWorkDir(req, workDir)
}

// status prints one of the driver's progress lines.
func status(msg string) { fmt.Fprintf(os.Stderr, "[warden] %s\n", msg) }

// newWorkDir saves the build's state file and only then makes the build's
// work directory, the first thing a build creates (DRV-61): the state names
// this process and the directory the work directory is made in, which reap
// needs and the build ID does not give.
func (d *Driver) newWorkDir(req *driver.BuildRequest, start *driver.Start) (string,
	error) {
	if start.StateFile != "" {
		ps := d.procs
		if ps == nil {
			ps = &hostProcesses
		}
		self, err := ps.self()
		if err != nil {
			return "", err
		}
		root, err := tmpRoot(req.TempDir)
		if err != nil {
			return "", err
		}
		err = drivercmd.SaveState(start.StateFile, state{Run: self, TmpRoot: root})
		if err != nil {
			return "", err
		}
	}
	return driver.NewWorkDir(req, workDirName(start.BuildID))
}

// tmpRoot is the directory a build's work directory is made in, absolute:
// tempDir, the request's, else the system's.
func tmpRoot(tempDir string) (string, error) {
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	root, err := filepath.Abs(tempDir)
	if err != nil {
		return "", fmt.Errorf("the temporary directory %s: %w", tempDir, err)
	}
	return root, nil
}

// runVMs runs the relay step (its VM, its claim) and only once it has
// returned, with the relay serving the build link's DHCP lease, the trust step (its
// certificate, in the build's clone of the disk) and then the build VM step, then
// reports the environment started and waits for warden's stop. The two VMs' steps
// each return their stop. warden's stop ends ctx, as the end of the driver's input:
// one that came by the end of a step starts no further one, and is no failure
// (DRV-50). The trust step itself is not cut short, so that it always detaches.
func runVMs(ctx context.Context, host driver.Host, relayStep func() (func(), error),
	trustStep func() error, buildStep func() (func(), error)) error {
	stopRelay, err := relayStep()
	if err != nil {
		return err
	}
	defer stopRelay()
	if ctx.Err() != nil {
		return nil
	}
	if err := trustStep(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	stopBuild, err := buildStep()
	if err != nil {
		return err
	}
	defer stopBuild()
	if err := host.Started(); err != nil {
		return err
	}
	host.Wait(ctx)
	return nil
}

// bootError explains a build VM that failed to boot.
func bootError(err error) error {
	// VZErrorDomain code 6: macOS caps running macOS guests at two.
	if strings.Contains(err.Error(), "VZErrorDomain code=6") {
		return driver.Fixable(
			"wait for another vz build, or another macOS VM "+
				"(UTM, Tart, ...), to finish, then retry",
			"booting build VM: macOS allows at most two running "+
				"macOS virtual machines, and two are running")
	}
	return fmt.Errorf("booting build VM: %w", err)
}

// cloneBuildDisks makes per-build copy-on-write clones of the base disk and
// its auxiliary storage. The auxiliary storage (NVRAM) is written at boot and
// locked by the running VM, so each build boots from its own clone too;
// otherwise a second concurrent build fails with "Failed to lock auxiliary
// storage".
func cloneBuildDisks(workDir, diskImage string) (buildDisk, buildAux string, err error) {
	buildDisk = filepath.Join(workDir, "build-disk.img")
	if err = CloneDisk(diskImage, buildDisk); err != nil {
		return "", "", fmt.Errorf("cloning build disk: %w", err)
	}
	buildAux = filepath.Join(workDir, "aux-storage")
	auxSrc := filepath.Join(filepath.Dir(diskImage), "aux-storage")
	if err = CloneDisk(auxSrc, buildAux); err != nil {
		return "", "", fmt.Errorf("cloning auxiliary storage: %w", err)
	}
	return buildDisk, buildAux, nil
}

// PrepareCommand is how a user prepares the vz base image. It needs root:
// readying the image writes root-owned system files into it.
const PrepareCommand = "sudo warden image prepare --driver vz"

// resolveImage returns the base disk for a build. A build never restores an
// image itself: that is a 25+ GB download, needs root, and belongs to
// `warden image prepare`, so a missing image fails immediately with that
// command.
func (d *Driver) resolveImage(image string) (string, error) {
	if image == "" {
		dir, err := d.cache().ImageDir()
		if err != nil {
			return "", err
		}
		if dir == "" {
			return "", driver.Fixable(PrepareCommand,
				"no prepared macOS base image in %s", d.cache().CacheDir)
		}
		return filepath.Join(dir, "disk.img"), nil
	}
	if _, err := os.Stat(image); err == nil {
		return image, nil
	}
	if !strings.Contains(image, "://") {
		return "", driver.Fixable("",
			"--image %s: no such file (give a disk.img path or an IPSW URL)", image)
	}
	return d.cache().RestoreIPSW(image)
}

// buildVMConfig is what a build asks of the VM constructor, on which the
// build link's class rests (docs/guide.md, "The build link"): the build's
// own disk and NVRAM clones, the image's platform files, which it only
// reads, and the build's end of its socket pair as the only network device.
// No shared directory and no NAT: warden-io is baked into the disk image and
// all runtime communication goes through the relay's HTTP API.
func buildVMConfig(disk, aux, platformDir string, buildFD, cpus, memoryMB int) macOSVMConfig {
	return macOSVMConfig{
		CPUs:               cpus,
		MemoryMB:           memoryMB,
		DiskImagePath:      disk,
		AuxStoragePath:     aux,
		HardwareModelPath:  filepath.Join(platformDir, "hardware-model"),
		MachineIDPath:      filepath.Join(platformDir, "machine-id"),
		FileHandleSocketFD: buildFD,
	}
}

// checkPlatform refuses the driver unless this host and this build can run
// it: macOS on Apple Silicon, a build with the bindings and the guest files,
// and a driver binary signed with the virtualization entitlement. run, its
// probe, doctor and image-prepare run it first, before any relay, download or
// VM. A driver without its guest files is refused by all four, also by a build
// from a prepared image, which needs none: one rule, and the driver is not one
// to use. The signature comes last, since a plain go build leaves out both and
// signing it by hand would not make that driver whole.
func checkPlatform() error {
	if err := platformCheck(); err != nil {
		return err
	}
	if _, err := wardenIO(); err != nil {
		return err
	}
	return signatureCheck()
}

// checkSignature refuses a driver that is not signed with the virtualization
// entitlement, read from the signature of its own executable. A driver that
// cannot find its own executable path passes.
func checkSignature() error {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	out, err := exec.Command(
		"codesign", "-d", "--entitlements", ":-", exe).Output()
	if err != nil || !strings.Contains(string(out),
		"com.apple.security.virtualization") {
		return driver.Fixable(
			"sign it: codesign --sign - --entitlements entitlements.plist "+exe+
				" (make build does this)",
			"vz driver requires warden-driver-vz to be signed with the "+
				"com.apple.security.virtualization entitlement")
	}
	return nil
}

// platformError is checkPlatform's verdict on the target and on whether the
// build compiled the bindings, as a pure function so every row is testable
// on any host. A build without the bindings is refused even on darwin/arm64,
// where its stub would otherwise hand a build a nil VM and no error.
//
// The fix names only drivers that exist for the host: finch, podman and docker
// for Linux, Windows and every Mac; qemu for Linux and an Apple Silicon Mac,
// not for Windows or an Intel Mac. None of them runs a macOS guest, so the fix
// says which guest they are for.
func platformError(goos, goarch string, bindings bool) error {
	if goos != "darwin" || goarch != "arm64" {
		others := "finch, podman or docker"
		if goos == "linux" {
			others = "qemu, finch, podman or docker"
		}
		return driver.Fixable("for a Linux guest, use --driver "+others+" on this host",
			"vz driver requires macOS on Apple Silicon (got %s/%s)", goos, goarch)
	}
	if !bindings {
		return driver.Fixable("build it from source on this Mac "+
			"(xcode-select --install, then make build), "+
			"or, for a Linux guest, use --driver qemu, finch, podman or docker",
			"this warden-driver-vz was built without cgo, so it cannot run vz builds")
	}
	return nil
}

// DefaultCacheDir returns the default path for cached VM images. Under sudo
// it is the invoking user's, not root's, so `sudo warden image prepare`
// prepares the image that user's builds use.
func DefaultCacheDir() string {
	home, _ := os.UserHomeDir()
	if u := sudoUser(); u != nil {
		home = u.HomeDir
	}
	return filepath.Join(home, ".cache", "warden", "images")
}

// sudoUser is the user who ran warden through sudo, or nil when warden is
// not running as root on someone's behalf.
func sudoUser() *user.User {
	if os.Geteuid() != 0 {
		return nil
	}
	name := os.Getenv("SUDO_USER")
	if name == "" || name == "root" {
		return nil
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil
	}
	return u
}

func defaultCacheDir() string {
	return DefaultCacheDir()
}

// checkLink refuses, before anything boots, an image whose warden-boot
// predates the per-build link and a link a host interface uses. cache is the
// image cache, which decides the fix the refusal names.
func checkLink(diskImage string, cache *ImageCache, req *driver.BuildRequest) error {
	if err := imageStamp(filepath.Dir(diskImage), cache).Check(); err != nil {
		return err
	}
	return driver.CheckHostLink(req.Link())
}

// checkRequest is checkLink, then the relay's resolvers ([vm] dns, or the
// Mac's), which replace req.DNS for the claim (upstream_dns).
func checkRequest(diskImage string, cache *ImageCache, req *driver.BuildRequest) error {
	if err := checkLink(diskImage, cache, req); err != nil {
		return err
	}
	return setRelayDNS(req, os.ReadFile)
}

// imageStamp describes a prepared image's link-channel stamp. An image
// prepared before warden-boot took the build link by DHCP bakes the old
// address and must be re-prepared once (in place, no IPSW restore). The fix
// depends on where the image is: `warden image prepare` with no source
// refreshes the active image, with the directory as its source refreshes
// another cache image (and makes it active), and cannot re-prepare an
// --image disk outside the cache.
func imageStamp(imgDir string, cache *ImageCache) driver.LauncherStamp {
	rebuild := PrepareCommand
	switch active, _ := cache.ImageDir(); {
	case !insideDir(imgDir, cache.CacheDir):
		rebuild = customImageFix(cache.CacheDir)
	case !sameDir(imgDir, active):
		rebuild = PrepareCommand + " " + imgDir +
			" (refreshes it and makes it active), " +
			"or omit --image to build from the active image"
	}
	return driver.LauncherStamp{What: "vz prepared macOS image (warden-boot)",
		Path: filepath.Join(imgDir, linkStampName), Rebuild: rebuild,
		Required: true}
}

// customImageFix is the remedy for a stale --image disk outside the image
// cache: build from the cache's image, which PrepareCommand prepares or
// refreshes in place.
func customImageFix(cacheDir string) string {
	return "omit --image to build from the prepared image in " + cacheDir +
		" (`" + PrepareCommand + "` prepares or refreshes it); " +
		"an image outside that cache cannot be re-prepared in place"
}

// insideDir reports whether path is dir or below it.
func insideDir(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// LauncherStamps lists the vz assets with a link-channel stamp: the active
// prepared image in the default cache, when there is one.
func LauncherStamps() []driver.LauncherStamp {
	return launcherStamps(&ImageCache{CacheDir: defaultCacheDir()})
}

func launcherStamps(cache *ImageCache) []driver.LauncherStamp {
	dir, _ := cache.ImageDir()
	if dir == "" {
		return []driver.LauncherStamp{{What: "vz prepared macOS image (warden-boot)",
			Rebuild: PrepareCommand, Required: true}}
	}
	return []driver.LauncherStamp{imageStamp(dir, cache)}
}
