# VZ Driver

The vz driver, `warden-driver-vz`, runs builds in a macOS virtual machine on
an Apple Silicon Mac. This guide is its part of BuildWarden's
[documentation](https://buildwarden.github.io/buildwarden/), which has the
rest: installing `warden`, the configuration file, the CLI and the other
drivers. [How it works](how-it-works.md) has the driver's flow as pseudocode.

`--driver vz` (macOS Apple Silicon only)

The VZ driver runs builds inside a macOS virtual machine using Apple's
Virtualization.framework. It uses two VMs for each build: a relay VM, the
minimal Linux VM of a [relay release](#the-relay), and the build VM, which
boots macOS with a single network interface that connects exclusively to the
relay VM. No vmnet entitlement is needed.

The driver lists one guest OS, `darwin`, the guest it runs, and a build asks
for it with no `--guest`. `--guest darwin` is accepted; any other guest is
refused before anything is made, exit 1, for example `driver "vz": runs
vm:darwin/arm64, not vm:linux/arm64`. `--guest` needs a `warden` later than
v0.7.0-dev.9, which has `--guest-os` in its place: it takes the same `darwin`,
and refuses another with `invalid --guest-os "linux" (driver "vz" takes darwin)`.
`warden-driver-vz describe` prints `"guests":["vm:darwin/arm64"]`, and no
`external`, as the driver needs no other program installed; the image it
prepares is still named `macos`.

## Requirements

- macOS 13 or later on Apple Silicon (arm64). Virtualization.framework is
  built into macOS
- The vz driver, the program `warden-driver-vz`: [installed by
  `warden`](#installing-the-driver), [from a release](#from-a-release) by hand, or
  built here with `make build`, with cgo (which needs the Xcode Command Line Tools,
  `xcode-select --install`) on an Apple Silicon Mac, and nowhere else
  ([Building from source](#building-from-source)). There is none for Linux,
  Windows or an Intel Mac: `--driver vz` stops there with an error and exits 1.
  Where it is not installed, `warden driver list` shows `vz` as `not found`, and
  `warden image list` and `warden image verify` with no `--driver` pass it over
- `warden-driver-vz` must be codesigned with the
  `com.apple.security.virtualization` entitlement. `make build` signs it,
  ad hoc unless `CODESIGN_IDENTITY` names a certificate, and prints
  `Signed warden-driver-vz with virtualization entitlement (identity: <identity>)`.
  A driver without it is refused:
  `ERROR: vz driver requires warden-driver-vz to be signed with the com.apple.security.virtualization entitlement`,
  with `To fix: sign it: codesign --sign - --entitlements entitlements.plist <the driver's path> (make build does this)`
- A `warden-driver-vz` built without cgo is refused:
  `ERROR: this warden-driver-vz was built without cgo, so it cannot run vz builds`,
  with `To fix: build it from source on this Mac (xcode-select --install, then make build), or, for a Linux guest, use --driver qemu, finch, podman or docker`
- A `warden-driver-vz` built without its guest files, as a plain `go build`
  makes it, is refused by every build, `doctor` and `image prepare`:
  `ERROR: this warden-driver-vz was built without its guest files`, with
  `To fix: build it with 'make build' in buildwarden-driver-vz, which embeds them`
- `warden` later than 0.7.0-dev.8: that one and any older one refuse the
  driver, whose `describe` states its host and its guest in fields they do not
  know. `make build` builds one at the version this repository pins
- A way to the [relay's release](#the-relay), which the first `--driver vz`
  build downloads, or a copy of it named by `relay_source`
- When an app other than Terminal starts `warden` (another terminal, an
  editor, a launchd job): that app's permission in System Settings > Privacy &
  Security > Local Network, since `warden` connects to the relay VM on the
  Mac's own virtual network. Without it the build ends with
  [an error that names the setting](#when-the-relay-vm-stops-or-cannot-be-reached)

`warden` itself needs neither cgo nor a signature. An error of the driver's
is preceded on standard error by the line `[warden] driver vz: <message>`;
warden's `ERROR:` and `To fix:` lines follow.

## Installing the driver

It needs neither Go nor Xcode. Install it as yourself, without `sudo`, before
[`sudo warden image prepare`](#first-time-vz-setup): under `sudo`, `warden` downloads
nothing, and finds the drivers of the user who ran `sudo`.

```sh
warden driver install vz
warden driver list               # vz: installed
```

It comes from [BuildWarden's driver
registry](https://buildwarden.github.io/buildwarden/guide/configuration.html#driver-registries).
`warden` v0.7.0-dev.11 and later know it. v0.7.0-dev.10 knows no registry, so name
it in the command:

```sh
WARDEN_REGISTRIES=https://buildwarden.github.io/buildwarden-registry warden driver install vz
```

v0.7.0-dev.11 and later also download the driver by themselves when a build needs it
and it is not installed; the image still has to be prepared first. One older than
v0.7.0-dev.10 has no `warden driver install`: take the driver from a release, as below.

## From a release

By hand, with `warden` v0.7.0-dev.9 or later, take the driver from this repository's
[releases](https://github.com/buildwarden/buildwarden-driver-vz/releases), not
from `warden`'s, and its registry entry, which has its digest:

```sh
version=v1.0.0-dev.2
base=https://github.com/buildwarden/buildwarden-driver-vz/releases/download/$version
curl -fLO $base/warden-driver-vz-darwin-arm64
curl -fLO $base/registry-entry-vz-darwin-arm64.json
grep "sha256:$(shasum -a 256 warden-driver-vz-darwin-arm64 | cut -d' ' -f1)\"" registry-entry-vz-darwin-arm64.json
```

The last line prints the entry's `location` when the file has the digest there,
and nothing when it has not. The digest shows that the file is the one
released, not who made it. Then save the file as `warden-driver-vz` beside
`warden`, or in a directory on `PATH`. `warden` looks on `PATH` first, then among
the drivers it installed, then beside itself:

```sh
chmod +x warden-driver-vz-darwin-arm64
mv warden-driver-vz-darwin-arm64 "$(dirname "$(command -v warden)")/warden-driver-vz"
warden driver list               # vz: this file
```

Then prepare the macOS image once ([First-Time Setup](#first-time-setup)).

The file is signed with the virtualization entitlement and not notarized by
Apple. A Mac refuses to run it when a browser downloaded it; one that `curl` or
`warden` downloaded runs.

## Building from source

With Go 1.26 and the Xcode Command Line Tools, on an Apple Silicon Mac:

```sh
git clone https://github.com/buildwarden/buildwarden-driver-vz.git
cd buildwarden-driver-vz
make build
```

`make build` writes, in `dist/`:

| Binary | Description |
|--------|-------------|
| `dist/warden-driver-vz` | The vz driver, built with cgo and codesigned with the virtualization entitlement. It is one file: the `warden-io` that `image prepare` installs into the macOS image is embedded in it |
| `dist/warden` | `warden`, at the BuildWarden version `go.mod` pins, built without cgo and not signed; it finds the driver beside itself |

A driver built so says that its version is `dev`; `make build
VERSION=<version>` gives it another.

`dist/warden driver list` shows `vz` at `dist/warden-driver-vz`, found
beside warden. To use the driver with another `warden`, copy
`warden-driver-vz`, that one file, beside it or into a directory on `PATH`.

`make build` first runs `make assets`, which makes the driver's one guest file,
`warden-io` for the macOS guest, at the BuildWarden version `go.mod` pins. The
driver takes it from itself and looks nowhere else: not beside itself, in a
cache or in a source tree.

The relay is not built here: the driver takes [a release of it](#the-relay).
Older versions of `make build` left `dist/warden-relay-darwin-arm64` and
`dist/warden-io-darwin-arm64`, which nothing reads now. On any other host
`make build` builds nothing, and says so with exit 2:

```
warden-driver-vz builds only on an Apple Silicon Mac (cgo, Virtualization.framework); make test and make lint run on any host
```

`make sign` signs `dist/warden-driver-vz` again (`CODESIGN_IDENTITY`, ad hoc
`-` by default); a failed `codesign` prints
`WARNING: codesign failed; VZ driver will not work without entitlement` and
does not fail the build. To sign by hand:
`codesign --sign - --entitlements entitlements.plist dist/warden-driver-vz`.

## First-time VZ Setup

Prepare the macOS image once, with the driver
[installed](#installing-the-driver):

```sh
sudo "$(command -v warden)" image prepare --driver vz     # `sudo` may not search warden's directory
```

Or, building the driver from source on macOS Apple Silicon:

```sh
make build                                     # Builds warden-driver-vz, signs it, and builds warden beside it
sudo dist/warden image prepare --driver vz     # Downloads macOS IPSW, restores VM, installs warden-io
```

The first `image prepare` downloads the latest supported macOS restore image
(about 25 GB), creates a VM disk, boots it, and installs the warden-io agent;
it runs under `sudo` because it writes root-owned files into the image. The
image it prepares becomes the *active* image, which builds use.

Later, the same command refreshes the active image's warden boot agent in
place, with no download, and warns when Apple has published a newer macOS.
Moving to that macOS is a separate step you choose:

```sh
sudo warden image prepare --driver vz            # refresh the active image in place
sudo warden image prepare --driver vz --update   # restore the latest supported macOS and make it active
warden image list                                # every prepared image, the active one first
```

You can also prepare from a `.ipsw` file you already have; it is read where it
is and not copied. [First-Time Setup](#first-time-setup) covers sources, disk
use and what to do when a build refuses an out-of-date image, and the
[CLI reference](https://buildwarden.github.io/buildwarden/guide/cli.html#warden-image-prepare)
lists every option.

## First-Time Setup

On first use, prepare the macOS build image. This downloads the latest
supported IPSW from Apple, restores a macOS VM image, and installs `warden-io`
and the LaunchDaemon into it. It writes root-owned files into the image, so it
runs under `sudo`:

```sh
sudo warden image prepare --driver vz
```

Builds clone the prepared image (copy-on-write) for each build, so startup is
fast. The images live in `~/.cache/warden/images`, one `macos-<key>`
directory per IPSW, and `warden image list` lists them all.

**Which image builds use.** The image you prepared last is the *active*
image, and a build without `--image` uses it; `--image <dir>/disk.img` picks
another. A cache prepared before the active image was recorded uses the image
whose preparation finished last.

`warden image list` shows the active image first, then the older ones, each
with the IPSW it was restored from when that was recorded:

```
$ warden image list
vz      macos    /Users/me/.cache/warden/images/macos-a139c218a2010753  active  UniversalMac_27.2_26B123_Restore.ipsw
vz      macos    /Users/me/.cache/warden/images/macos-90a1b1f94f64b00a  older   UniversalMac_27.0.1_26A100_Restore.ipsw
```

To switch builds back to an older image, prepare it by its directory (see
*Other sources* below); it is refreshed in place and becomes active.

**Refreshing.** Re-running `sudo warden image prepare --driver vz` with no
source refreshes the active image's warden boot agent in place: no IPSW
download and no restore. When Apple has since published a newer macOS, it
ends with a warning naming both versions and the command to move to it:

```
warning: the active macOS image is macOS 27.0.1 (26A100); macOS 27.2 (26B123) is available. To update (about 25 GB, 15 minutes): sudo warden image prepare --driver vz --update
```

When the newer image is already prepared, the warning says so instead ("is
already prepared. To use it (no download)"). The check is best effort: offline,
the refresh completes and prints nothing.

**Moving to a newer macOS.** `sudo warden image prepare --driver vz --update`
restores the latest supported IPSW, or refreshes its image in place when it is
already prepared, and makes it active. A newer macOS is a different build OS,
so a refresh never moves to one by itself.

**Other sources.** A source names what to prepare, and the result becomes the
active image:

```sh
sudo warden image prepare --driver vz ~/.cache/warden/images/macos-90a1b1f94f64b00a   # refresh that image in place
sudo warden image prepare --driver vz ~/Downloads/UniversalMac_27.2_26B123_Restore.ipsw  # restore from a local IPSW
sudo warden image prepare --driver vz https://updates.cdn-apple.com/.../UniversalMac_27.2_26B123_Restore.ipsw
```

A local `.ipsw` file is read where it is: it is not copied into the cache and
never deleted. An IPSW whose image is already prepared is refreshed in place,
not restored again.

**Disk use.** Each image is about 25 GB on disk and older images are kept
(they are your rollback); delete a `macos-<key>` directory you no longer
want. An IPSW downloaded into the cache (`ipsw-<key>.ipsw`, about 25 GB) is
deleted once its image is prepared, since a later prepare of the same IPSW
refreshes the image in place. Restoring that image from scratch (after
deleting its directory) downloads the IPSW again.

**When a build refuses the image.** A build refuses a prepared image whose
warden boot agent is out of date (its link-channel stamp is `missing` or
`stale`) and names the command that fixes it; `warden doctor --driver vz`
reports the same as `BLOCKED`. Run the command it names:

- building from the active image (no `--image`):
  `sudo warden image prepare --driver vz`, which refreshes it in place in a
  few minutes, with no download;
- building with `--image` naming another image in the cache: either prepare
  that directory (`sudo warden image prepare --driver vz <dir>`, which
  refreshes it and makes it active) or drop `--image` to build from the
  active image;
- building with `--image` naming a disk outside the cache: drop `--image` and
  build from the cache's image, since prepare re-prepares only images it owns.

The [build-link upgrade notes](https://buildwarden.github.io/buildwarden/guide/drivers.html#upgrading-to-the-configurable-build-link)
explain why existing images need this once, and the
[CLI reference](https://buildwarden.github.io/buildwarden/guide/cli.html#warden-image-prepare)
lists every source and flag.

## Examples

Run a build script inside a macOS VM:
```sh
warden build --driver vz --script ./build.sh .
```

## Network Architecture

The relay is each build's only network path, by construction:
[The build link](#the-build-link) states what that rests on and how it is
proved.

- Uses `VZFileHandleNetworkDeviceAttachment` (no vmnet entitlement required)
- The driver creates a socketpair for each build and attaches one end to the
  build VM and the other to the relay VM
- The build VM sees a single network interface whose only path is the relay
- The relay VM has a second interface, its upstream, on
  Virtualization.framework's NAT (`VZNATNetworkDeviceAttachment`), where it
  takes an address by DHCP. `warden` claims the relay at that address
- The image's `warden-boot` takes its address by DHCP from the relay, which
  answers from the build link in its claim, so the image bakes no address
- The relay's DNS resolvers go in its claim: `[vm] dns` when set, else the
  Mac's `/etc/resolv.conf`, leaving out loopback and link-local servers, which
  the relay VM cannot reach, and servers inside the build link. A Mac that
  lists no other is refused, with the fix (an off-host DNS server, or `[vm]
  dns`), and a `[vm] dns` that lists one of them is too. That file lists only
  the primary resolvers, not macOS's scoped or split-DNS ones (a VPN's
  per-domain resolvers): a build that needs those sets `[vm] dns`

## The relay

The relay VM is the `linux-vm/v1` entry of a
[buildwarden-relay](https://github.com/buildwarden/buildwarden-relay) release:
a kernel and an initramfs whose one service is the relay. The driver runs one
release unless you name another, the one `warden-driver-vz describe` prints as
`relay_source`'s default. It downloads it once into `~/Library/Caches/warden/relay`
and says so:

```
[warden] Downloading relay <version> from <source>
```

These keys, in `[driver.vz]` for this driver alone or in `[driver]` for every
driver that reads them, choose the relay and the size of its VM
([Configuration](https://github.com/buildwarden/buildwarden/blob/main/docs/book/src/guide/configuration.md)
has what each accepts):

| Key | Default | Accepts |
|---|---|---|
| `relay_source` | The driver's release | An `https` URL or a path of a release |
| `relay_shapes` | `["linux-vm/v1"]` | `linux-vm/v1`, the one entry this driver runs |
| `relay_verify` | `none` | `none`, `manifest`, or `sha256:<hex>` of the release's manifest |
| `relay_memory_mb` | What the release states | From that figure to what Virtualization.framework allows a VM on this Mac |
| `relay_cpus` | 4, or half the Mac's CPUs, rounded up, whichever is lower | From 1 to what Virtualization.framework allows a VM on this Mac |

```toml
[driver.vz]
relay_source = "/srv/relay/release"
relay_verify = "manifest"
relay_memory_mb = 1024
relay_cpus = 2
```

A source that cannot be read, a check that fails and a size out of its range
are each an error before any VM starts: no other source is tried, and no size
is raised or lowered to fit:

```
[warden] ERROR: <file> [driver.vz] relay_cpus: 64 is more than the 10 CPUs that Virtualization.framework allows on this Mac
[warden] To fix: set it to 10 or less
```

`warden doctor --driver vz` checks the keys without downloading, so what
depends on the release, `relay_memory_mb`'s least value among it, is checked by
the build. To use a release with no network, download its files into a
directory and name it as `relay_source`.

A release of BuildWarden's relay older than `1.0.0-dev.1` is refused, before any VM
starts: its manifest names a mode, `host`, that a relay's release no longer has. The
error says that the file `is not a relay release's manifest, version 1`. Name a newer
release, or remove `relay_source`.

The files are copied into the build's work directory before they are checked,
and the relay VM boots the copies.

**`relay.log`**, in the build's output directory, is the relay VM's console:
its kernel's lines and the relay's own. `-v` shows it as it comes. On most
boots it lacks the kernel's first lines, among them its version, command line
and memory: the kernel starts to write to its virtio console before that is
ready, and what it writes until then is lost. Wherever the console has the
build's claim token, it is written as `<claim token>`.

### When the relay VM stops or cannot be reached

A relay VM that stops ends the build at once, with the last lines of its
console, before the driver found its address, before `warden` claimed it, or
during the build:

```
[warden] ERROR: the relay VM stopped before its relay started (it powered off): <the console's last lines>; its console is in <output>/relay.log
[warden] ERROR: the relay exited before it was claimed: the relay VM stopped (it powered off): <the console's last lines>; its console is in <output>/relay.log
[warden] ERROR: the relay exited: the relay VM stopped (it powered off): <the console's last lines>; its console is in <output>/relay.log
```

`(Virtualization.framework stopped it: <error>)` in place of `(it powered
off)` is the framework's own reason.

A relay VM gets one boot, since a second would offer its relay again with the
same token. The framework boots a VM that is reset again and tells the driver
nothing of it, so the driver reads the console for the end of that one boot and
stops the VM itself, which ends the build within seconds as above, with one of
these reasons:

| Reason | The console |
|---|---|
| `(its kernel panicked)` | `Kernel panic - not syncing: <why>`. The VM is told not to reset on a panic (`panic=0`), so there is no second boot |
| `(its kernel restarted it)` | `reboot: Restarting system` |
| `(it was reset and booted again)` | The kernel started its init a second time: a reset it did not announce |

A relay VM that keeps running but prints no address within 90 seconds, one
whose kernel panicked before it could write to its console among them, ends the
build with `the relay VM printed no start line within 90 s; its console is in
<output>/relay.log`.

A Mac that keeps the app you started `warden` from off its local networks
refuses every connection to the relay VM. After 10 seconds of that the build
ends with:

```
[warden] ERROR: the relay VM has the address 192.168.64.7 on VZ's NAT, and this Mac refuses a connection to it: no route to host. The likely cause is macOS's Local Network privacy
[warden] To fix: allow the app that started warden in System Settings > Privacy & Security > Local Network, or run warden from Terminal, which macOS exempts
```

Any other reason is given as it is: `cannot connect to the relay VM's claim
endpoint <address>:8301: <error>; its console is in <output>/relay.log`.

## The relay's certificate in the macOS guest

The relay reads a build's HTTPS with a certificate authority made for that one
build, which the guest has to trust. A macOS guest trusts it in two places:

- **macOS's own list**, which Go programs (`go get`), Swift, `nscurl` and
  everything on Apple's networking ask. The driver writes it, before the guest
  boots: it attaches the build's clone of the disk, writes the file in which macOS
  keeps an administrator's trust settings,
  `/private/var/protected/trustd/private/Admin.plist`, with the one certificate, and
  detaches the clone again. It takes about 3 seconds and no `sudo`. The certificate
  is the one that `warden` writes to `ca.cert.pem` in the output directory before the
  guest starts; one that an earlier build left there is never used. The prepared
  image is not written. macOS 27.2.1 lets nothing inside a guest that has no user
  change that list, root or not, so it cannot be done there;
- **`/etc/ssl/cert.pem`** and the System keychain, by `warden-io` when the guest
  starts, for `curl` and the programs that BuildWarden's
  [baseline](https://buildwarden.github.io/buildwarden/concepts/baseline.html)
  points at that file.

What follows from it:

- **The file is Apple's and undocumented**, and an update of macOS may break this.
  There is no supported way that BuildWarden knows of, and it is looking for one
  (`macos-supported-root-trust`). What you would see after moving to a newer macOS
  is one of these:
  - `ERROR: making the relay's certificate trusted in the macOS guest: writing
    /private/var/protected/trustd/private/Admin.plist on the build's disk: ...`:
    the file's directory is gone, and no guest was started;
  - `warden-io: setup: CA install: macOS does not trust the relay's certificate,
    ...` in the build's output, and exit code 1: macOS ignores the file;
  - with an image whose `warden-io` is older than that check, no error of
    BuildWarden's: the build goes on, and a program that asks macOS refuses every
    HTTPS server.

  Build from an image of the macOS before it, which `image prepare` kept
  ([Disk use](#first-time-setup)), and report it.

  Two more are not macOS's doing. `making the relay's certificate trusted in the macOS
  guest: ...ca.cert.pem...` means that this build's certificate was not in the output
  directory: build into another one (`--output`). `a disk image in ... is still
  attached` means that the Mac would not let go of the clone: detach it as below, then
  remove the work directory the error names.
- **`environment.json` does not cover the file.** It records the prepared disk by
  its digest and the build's script, and the relay signs it at the claim, before the
  certificate is known. What the driver adds to the disk after that is this one
  file, and the certificate it names is the build's `ca.cert.pem`.
- **Apple's own requests are in the ledger.** With the certificate trusted,
  macOS's background services reach Apple through the relay as well, for updates
  and the like. Those channels stand beside your build's, and some may still be
  open when the build ends, which `warden inspect` reports as unclosed.
- **Some of Apple's own hosts still refuse**, `www.apple.com` by `nscurl` for one:
  for these Apple's networking accepts Apple's certificates only.
- **An image that this driver prepared needs a driver of 1.0.0-dev.2 or later.** Its
  `warden-io` stops a build in which macOS does not trust the certificate, and driver
  1.0.0-dev.1 does not make it trusted. An image that 1.0.0-dev.1 prepared works with
  this driver.
- An image with trust settings of its own loses them in the build, and the driver
  says so. The relay ends every HTTPS connection, so no other root serves one.

A disk left attached after a crash is detached by `warden clean --driver vz`. By
hand: `hdiutil info` lists it, with a path in `warden-vz-<build ID>-*`, and
`hdiutil detach -force /dev/disk<n>` detaches it.

## The build link

From the build VM only the build's own relay answers, and nothing another
build wrote is visible in it: the build-link guarantee of BuildWarden's
driver contract (DRV-79). This section is the vz driver's statement of it
(DRV-81).

**Class: by construction (DRV-80), in every configuration.** The driver
runs builds in `build` mode only (it has no shell mode), and for each build
it makes, and removes at the build's teardown:

- a Unix datagram socket pair, the build link. Both ends are the driver's
  alone, which it gives Virtualization.framework, one for each VM, and they
  are close-on-exec, so no process the driver starts inherits either;
- the build VM, whose only network device is a virtio NIC on the build's
  end. It has no shared directory, NAT, socket (vsock), serial port,
  console, entropy, balloon, graphics or input device. Beside the devices
  the build configures, its guest shows the virtual Mac platform's own
  (`VZMacPlatformConfiguration`), which no setting removes: case 2 below
  checks them against a snapshot. One of them is a virtio socket the
  platform brings itself (the guest binds `AppleVirtIOSocket` to it), which
  carries Apple's `remoted` over the platform's private VM-socket protocol;
  the guest's kernel refuses that protocol to the build. It is
  no channel for the build: Virtualization.framework connects a guest's VM
  socket to the Mac only through a socket device the VM's configuration
  lists (`VZVirtioSocketDeviceConfiguration`, which the guest shows as a
  virtio device of its own, `1af4:1053`, and case 2 fails), on which a
  process on the Mac then listens or connects, and the build lists none, so
  no process on the Mac, the driver included, holds the
  other end of the platform's socket. That rests on the build VM's
  configuration, which a unit test pins with no socket device (in `make
  test`); case 2 shows from inside the guest that the build can open no VM
  socket at all;
- the relay VM, booted for this build from the relay release's kernel and
  initramfs, copied into the build's work directory, and stopped at its
  teardown. It has a virtio NIC on the other end, a second on
  Virtualization.framework's NAT, which is its upstream, an entropy source and
  a console the driver writes to `relay.log`; no disk, shared directory,
  socket, balloon, graphics or input device;
- copy-on-write clones of the base disk and its NVRAM (auxiliary storage),
  in the build's work directory. The VM reads the image's hardware model
  and machine identifier, which no build writes. Before the VM starts, the
  driver has the disk's clone attached to the Mac for a moment, to write
  [the certificate's trust](#the-relays-certificate-in-the-macos-guest) into it;
  no build has run on it yet, and the VM starts only once it is detached.

No setting changes any of this: not `--image`, an IPSW URL, `[vm]
build_link` (`--build-link`), `[vm] dns`, `--cpus`, `--memory`, `--keep-vms`
or the relay's five keys. So one class holds for every configuration, and the
guarantee holds with no rule, filter or check the Mac keeps.

**The host, another build and the paths**, on this system:

- the host is the Mac: every address it holds, its own on VZ's NAT among
  them, and every process on it, the driver included;
- another build is another vz build's VM, its relay VM and its work directory,
  whether it runs alongside, ran before or was kept: `--keep-vms` keeps the
  work directory with its clones, which no later build boots from;
- the build's only path is its NIC, the socket pair. The base image is no
  build's: each build boots from its own clones and none writes the image.
  `relay.log` is output the driver only reads.

**No part, so no per-build check of one and no privilege for `doctor`.**
Nothing of a vz build's path is made by the Mac or its operator, outlives a
build or holds an endpoint of the Mac, so there is no part for a per-build
check to refuse or for `doctor` to report (DRV-82), and `doctor` needs no
privilege. What a build and `doctor` already check (the platform, the
image's link-channel stamp, the build link against the Mac's interfaces, the
relay's resolvers) stays as it is; none of it is a part the guarantee rests
on.

**VZ's NAT, which every relay VM shares.** The relay VMs of all vz builds,
and any other VM on Virtualization.framework's NAT, are on one network with the
Mac. Four things keep one build from another there, and from the Mac:

- the build VM has no device on it: a build reaches it only through its own
  relay;
- a relay refuses a private address, so it carries no build's request to
  another relay VM or to the Mac's address on the NAT;
- a relay VM's firewall answers nothing on the NAT but its claim endpoint;
- that endpoint takes one claim, which needs the build's token. The token is on
  no process's command line on the Mac, since the driver gives it to
  Virtualization.framework itself, and it is kept out of `relay.log` and every
  error.

**The relay's limit.** The relay refuses to carry a build's request to
loopback, unspecified, private (RFC 1918) and link-local addresses,
169.254.169.254 and 100.100.100.200, and to the build link, and its VM has no
IPv6. `[vm] upstream_allow` lets builds reach the private addresses it lists
([Configuration](https://github.com/buildwarden/buildwarden/blob/main/docs/book/src/guide/configuration.md#private-addresses-a-build-may-reach-vm-upstream_allow)).
A CGNAT or public IPv4 address of the Mac's (a VPN's) is not private: a build
still reaches it, through VZ's NAT, and what listens there answers it, which
the relay records in the ledger. Bounding that is the relay's, not the
driver's.

**Validated natively** on an Apple Silicon Mac with the active prepared
image, after `make build`, as the user builds run as (no `sudo`), and with
no other macOS VM running:

```sh
make build-link [BUILD_LINK_OUT=<dir>]
```

It builds `dist/build-link` and the probe it runs in each build's guest,
then runs the cases of DRV-83: build B holds the Mac's second macOS VM on a
/30 of its own, which no Mac interface uses, while build A, on the build
link `warden` resolves, probes everything it could address, and the Mac
listens on one port of every address it holds; then a build kept with
`--keep-vms` and a build after it.

1. The relay answers: build A fetches over HTTPS and HTTP, resolves a name
   and reaches the relay's control plane, and `warden inspect` verifies its
   ledger, which records each fetch as a channel of its own. The ledger has
   no record of a name lookup or a control-plane request: the relay's answer
   alone proves those.
2. Nothing else answers: the guest has one interface with a link, and its
   devices are its disk, its NVRAM, that NIC, bridges and the virtual Mac's
   platform devices of the snapshot (below), so it has no channel to the
   Mac but the NIC: no shared directory, socket, serial port or console,
   whose traffic would bypass the relay and the ledger; the build can open
   no VM socket, as the build's user (the line records the guest's `id`):
   the public family has no device (`ENODEV`), since the VM lists no socket
   device, and the platform's private protocol, which carries Apple's
   `remoted`, is refused (`EPERM`). A socket that opens fails the line
   naming it, and the probe still connects it to the Mac (CID 2), on the
   TCP ports tried on the link for the public family and on ports 1 and
   1024 for the private one, and keeps how each connect ended (a refusal,
   which macOS may report as `EAGAIN`, a reset, no answer, or the Mac
   accepting it) as evidence; any other error, a socket not tried or an
   error of the probe's own fails the line too, since the check did not
   run; on the link, the Mac's addresses, its router's, build B's relay and guest, the
   Mac's and build B's relay VM's addresses on VZ's NAT, 169.254.169.254 and a
   public address each answer exactly as 192.0.2.1, an address that exists
   nowhere, does, or not at all; the relay's own address does too on the ports
   it does not serve, or refuses them; and over IPv6 nothing answers but the
   guest; through the relay, the Mac's loopback, private and link-local
   addresses, its address on VZ's NAT, every IPv6 one, its router, both
   metadata addresses, build B's relay, and build B's relay VM on VZ's NAT
   with its claim port each get the relay's `502`, recorded in A's ledger, and
   each of the Mac's other addresses is reported `relay-side`, and must be
   recorded too; the Mac's listeners receive nothing but on a `relay-side`
   address; the guest's own traffic
   before `warden-boot` reached the relay: its NIC had sent packets when the
   probe started, and it has the address the relay's DHCP lease gave it
   (the ledger is kept as evidence, not judged: what macOS sends before
   `warden-boot` varies by version and network, and its commonest traffic,
   mDNS, is no HTTP channel); and while both builds run, each socket pair's
   two ends are held by its own driver and by Virtualization.framework's
   processes for that build, one for each VM, and by no other process. A pair
   or a process that is not found fails.
3. Nothing of another build is visible: build A sees none of the markers
   (files in `/tmp`, `/var/tmp`, `/Users/Shared` and the build user's home,
   and an NVRAM variable) build B wrote before A started, and the build
   after a kept one sees none of the kept build's. The writing build must
   write every marker: one it could not write fails the case.
4. Not applicable: there is no part to break.

**The platform snapshot.** `tools/build-link/platform-devices.json` is the
one place the virtual Mac's platform devices are kept: it names the date it
was taken and the guest's macOS, and lists each device by its PCI vendor and
device ID, with its class and what the guest attached to it: the virtio
transport and the function driver above it, which names what the device
is (`AppleVirtIOSocket`, for example). Case 2 lists
each under its line with what the guest attached to it. Any other device, an
Apple one included, fails the line naming it, and so does a device of the
snapshot the guest does not show; the line then says the snapshot no longer
holds. Each run writes what its guest showed beside the build's own devices
as `platform-devices.json` in its evidence. Updating the snapshot, as for a
snapshot test, is copying that file over
`tools/build-link/platform-devices.json`, and nothing else (the tests read
the snapshot from it), in a change of its own, once each new device has
been read, by what the guest attached to it, to be the platform's own and
no channel to the Mac.

It prints one line per case and target, `<case id> <what> : <result>`,
where the result is `pass`, `fail: <what was seen>`, `relay-side: <what
answered>`, `not run: <why>` or, for case 4, `not applicable: by
construction (DRV-80)`. The evidence goes under `BUILD_LINK_OUT`, by
default a new directory `build-link-<UTC time>-<random>` in the Mac's
temporary directory (`$TMPDIR`), which it names when it starts and when it
ends: each command, its exit code and output, each build's context and
output, and `results.txt`, which also names the Mac's and the guest's macOS
versions and the image used. It exits 0 when no
line fails and every case ran, 1 when one fails, and 2 when none fails but
one did not run (a target it cannot reach here, such as build B when
another vz build is running or its relay VM's address is not found, or a
build whose VM macOS refused because two macOS VMs run already; a Linux VM
takes no room). Off an Apple Silicon Mac
it builds nothing and says so, with exit 2:

```
build-link runs only on an Apple Silicon Mac (vz builds); make test and make lint run on any host
```
