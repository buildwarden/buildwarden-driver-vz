# buildwarden-driver-vz

The BuildWarden vz driver: one driver, as its own binary that speaks the driver contract (seam 9), built on the kit.

This repository is one component of BuildWarden's componentization program,
which splits the project into components that meet only at written seams. The
umbrella design says where the program ends, which component holds what, and
the order of the phases:

- [Componentization](https://github.com/buildwarden/buildwarden/blob/main/docs/design/componentization.md)
- [Program north star](https://github.com/buildwarden/buildwarden/blob/main/docs/design/program-north-star.md)
- The seam specifications and their conformance suites:
  [`buildwarden/buildwarden-specs`](https://github.com/buildwarden/buildwarden-specs)

Work lands on the program trunk, `program/componentization`, by merged pull
requests only, and reaches `main` in the program's landing merge.

## Using it

The vz driver runs builds in a macOS VM on Apple's Virtualization.framework,
on an Apple Silicon Mac with macOS 13 or later. This repository holds the
driver's command (`cmd/warden-driver-vz`), the driver (`internal/vz`), its
image tooling (`tools/vz-image-prep`), the native proof of its build link
(`tools/build-link`), two native checks' initramfs (`tools/relay-vm-size`) and
its documents, [how it is released](docs/releasing.md) among them. `warden` finds
`warden-driver-vz` on `PATH`, then among the drivers it installed, then beside
itself.

`warden driver install vz` installs it, with `warden` v0.7.0-dev.11 or later;
v0.7.0-dev.10 must also be told the registry
([Installing the driver](docs/guide.md#installing-the-driver)). Each
[release](https://github.com/buildwarden/buildwarden-driver-vz/releases)
has it as one signed file.
To build and run it from this repository, with Go 1.26 and the Xcode Command Line Tools
(`xcode-select --install`), on an Apple Silicon Mac:

```sh
make build    # dist/warden-driver-vz, one file, signed; dist/warden, at the pin
dist/warden driver list   # vz: dist/warden-driver-vz, beside warden
sudo dist/warden image prepare --driver vz   # once: the macOS build image
dist/warden build --driver vz --script ./build.sh .
```

`make build` signs the driver with the virtualization entitlement
(`entitlements.plist`), ad hoc unless `CODESIGN_IDENTITY` names a
certificate; `make sign` signs it again. `warden`, and the `warden-io` that
`make build` embeds in the driver for the macOS image, are built from
BuildWarden at the version `go.mod` pins, without cgo. The driver is one file,
and can be copied anywhere by itself. The relay is a
release of
[`buildwarden/buildwarden-relay`](https://github.com/buildwarden/buildwarden-relay),
which the driver downloads ([The relay](docs/guide.md#the-relay)). On any other
host `make build` builds nothing and exits 2; `make test` runs the
tests, the driver contract's static tier among them, and `make lint` the
linters, on any host. `make driver-conformance` runs the contract's suite
against the driver, and `make build-link` proves the build link on the Mac
(the guide's "The build link"). [The guide](docs/guide.md) has the requirements, the
image, the messages and building from source; [How it
works](docs/how-it-works.md) the driver's flow. Report a defect at
[the issues](https://github.com/buildwarden/buildwarden-driver-vz/issues/new).

## License

Apache License 2.0; see [LICENSE](LICENSE).
