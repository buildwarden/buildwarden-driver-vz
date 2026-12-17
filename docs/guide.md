# VZ Driver

The vz driver, `warden-driver-vz`, runs builds in a macOS virtual machine on
an Apple Silicon Mac. This guide is its part of BuildWarden's
[documentation](https://buildwarden.github.io/buildwarden/), which has the
rest: installing `warden`, the configuration file, the CLI and the other
drivers. [How it works](how-it-works.md) has the driver's flow as pseudocode.

`--driver vz` (macOS Apple Silicon only)

The VZ driver runs builds inside a macOS virtual machine using Apple's
Virtualization.framework. The relay runs as a host process using gvisor
netstack, reading Ethernet frames from a socketpair. The build VM boots
macOS with a single network interface that connects exclusively to the
relay — no vmnet entitlement is needed.

The driver lists one guest OS, `darwin`, the guest it runs, and a build asks
for it with no `--guest-os`. `--guest-os darwin` is accepted; any other value
is refused before anything is made, exit 1, for example `invalid --guest-os
"linux" (driver "vz" takes darwin)`. `warden-driver-vz describe` prints
`"guest_os":["darwin"]`; the image it prepares is still named `macos`.

## Requirements

- macOS on Apple Silicon (arm64). Virtualization.framework is built into
  macOS
- The vz driver, the program `warden-driver-vz`, beside `warden` or on
  `PATH`. `make build` in this repository builds it with cgo (which needs the
  Xcode Command Line Tools, `xcode-select --install`) on an Apple Silicon
  Mac, and nowhere else ([Building from source](#building-from-source)). A
  release of `warden` has no vz driver, and neither has a build on Linux,
  Windows or an Intel Mac: `--driver vz` stops there with
  `ERROR: driver "vz" not found (searched PATH, then <directory>, where warden is installed)`
  and a `To fix:` line, and exits 1; `warden driver list` shows `vz` as
  `not found`, and `warden image list` and `warden image verify` with no
  `--driver` pass it over
- `warden-driver-vz` must be codesigned with the
  `com.apple.security.virtualization` entitlement. `make build` signs it,
  ad hoc unless `CODESIGN_IDENTITY` names a certificate, and prints
  `Signed warden-driver-vz with virtualization entitlement (identity: <identity>)`.
  A driver without it is refused:
  `ERROR: vz driver requires warden-driver-vz to be signed with the com.apple.security.virtualization entitlement`,
  with `To fix: sign it: codesign --sign - --entitlements entitlements.plist <the driver's path> (make build does this)`
- A `warden-driver-vz` built without cgo is refused:
  `ERROR: this warden-driver-vz was built without cgo, so it cannot run vz builds`,
  with `To fix: build it from source on this Mac (xcode-select --install, then make build), or use --driver container or --driver qemu`

`warden` itself needs neither cgo nor a signature. An error of the driver's
is preceded on standard error by the line `[warden] driver vz: <message>`;
warden's `ERROR:` and `To fix:` lines follow.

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
| `dist/warden-driver-vz` | The vz driver, built with cgo and codesigned with the virtualization entitlement |
| `dist/warden` | `warden`, at the BuildWarden version `go.mod` pins, built without cgo and not signed; it finds the driver beside itself |
| `dist/warden-relay-darwin-arm64` | The host relay, which the driver runs from beside itself |
| `dist/warden-io-darwin-arm64` | The agent `image prepare` installs into the macOS image, from beside the driver |

`dist/warden driver list` shows `vz` at `dist/warden-driver-vz`, found
beside warden. To use the driver with another `warden`, put the four files
beside it, or `warden-driver-vz` with its relay and `warden-io` in a
directory on `PATH`. On any other host `make build` builds nothing, and
says so with exit 2:

```
warden-driver-vz builds only on an Apple Silicon Mac (cgo, Virtualization.framework); make test and make lint run on any host
```

`make sign` signs `dist/warden-driver-vz` again (`CODESIGN_IDENTITY`, ad hoc
`-` by default); a failed `codesign` prints
`WARNING: codesign failed; VZ driver will not work without entitlement` and
does not fail the build. To sign by hand:
`codesign --sign - --entitlements entitlements.plist dist/warden-driver-vz`.

## First-time VZ Setup

After building from source on macOS Apple Silicon:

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

- Uses `VZFileHandleNetworkDeviceAttachment` (no vmnet entitlement required)
- The host relay process creates a socketpair and attaches one end to the VM
- gvisor netstack processes raw Ethernet frames on the host side
- The build VM sees a single network interface whose only path is the relay
- The image's `warden-boot` takes its address by DHCP from the host relay,
  which answers from the build link in its claim, so the image bakes no
  address
- The relay's DNS resolvers go in its claim: `[vm] dns` when set, else the
  Mac's `/etc/resolv.conf`, leaving out only servers inside the build link
  (the relay runs on the Mac, so a loopback resolver is reachable). That file
  lists only the primary resolvers, not macOS's scoped or split-DNS ones
  (a VPN's per-domain resolvers): a build that needs those sets `[vm] dns`
