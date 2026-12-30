# AGENTS.md

Context for AI agents working in this repository.

This is the BuildWarden vz driver (`buildwarden/buildwarden-driver-vz`), a component of the
componentization program. Its design, and the standards it follows until it
has its own, live in
[`buildwarden/buildwarden`](https://github.com/buildwarden/buildwarden):

- the program: `docs/design/componentization.md` and
  `docs/design/program-north-star.md`;
- the standards: `docs/development/README.md`;
- the Loop Contract (LOOP-01 to LOOP-09), the rules the development loop runs
  under in every repository it works in: `docs/development/loop-contract.md`,
  until it moves to
  [`buildwarden/buildwarden-ai-workflow`](https://github.com/buildwarden/buildwarden-ai-workflow), the
  loop's repository.

How work is designed, queued, reviewed and merged here is `LOOP.md` in
[`buildwarden/buildwarden-ai-workflow`](https://github.com/buildwarden/buildwarden-ai-workflow);
this repository's profile under it is [`loop-profile.yaml`](loop-profile.yaml).
Before pushing, run `make lint` and `make test`, and `make lint` with
`GOOS=darwin` and `GOOS=windows` when you touched files built for them.

## Where things are

| You need | Read |
|---|---|
| The binary's `main` | [`cmd/warden-driver-vz/`](cmd/warden-driver-vz/) |
| The driver: its commands for the kit, run, reap, doctor, images, the cgo bindings | [`internal/vz/`](internal/vz/); `command.go` maps the contract's commands |
| The relay it runs: the pinned release, its keys, its VM's size, its VM and console | `internal/vz/relay.go`, `relayvm.go`, `console.go`; the release is [`buildwarden/buildwarden-relay`](https://github.com/buildwarden/buildwarden-relay)'s |
| The relay's certificate made trusted in the build's clone of the disk | `internal/vz/trust.go`; the file it writes is Apple's and undocumented, and `testdata/Admin.plist` is one that worked |
| The build link's native proof, `make build-link` | [`tools/build-link/`](tools/build-link/) |
| The relay VM's size as its kernel has it, `make relay-vm-size`, and a VM that resets itself, `make relay-vm-reset` | [`tools/relay-vm-size/`](tools/relay-vm-size/) |
| The guest file the driver embeds, `warden-io` for the macOS image | [`internal/vz/guestfiles/`](internal/vz/guestfiles/), written there untracked by `make assets`, which `make build` runs; nothing else finds a guest file, and a test in `cmd/warden-driver-vz` checks that no file names a lookup of the kit's |
| The image tooling | [`tools/vz-image-prep/`](tools/vz-image-prep/) |
| The entitlement `make build` signs the driver with | [`entitlements.plist`](entitlements.plist) |
| How the driver is released: tags, a release's files, a dry run | [`docs/releasing.md`](docs/releasing.md); `.github/workflows/release.yml`, whose steps common to every driver are the kit's `driver-release`, and whose own steps [`tools/release/`](tools/release/) tests |
| What a user reads | [`docs/guide.md`](docs/guide.md) |
| The driver's flow, as pseudocode | [`docs/how-it-works.md`](docs/how-it-works.md): a change to the flow updates it in the same change (FLOW-15) |
| The kit, `warden`, `warden-io` and the contract's suite | `github.com/buildwarden/buildwarden` at the version `go.mod` requires (the kit pin); `make build` and `make driver-conformance` build them from it |

The kit pin moves by an ordinary item: `go get
github.com/buildwarden/buildwarden@<commit>`, then `make tidy`. Comments
in the moved code that name a path this repository does not have, such as
`specs/driver-contract/v1.md`, mean buildwarden's. The driver imports only
the kit of buildwarden's module: `driver`, `driver/buildlink`,
`driver/drivercmd`, `driver/linuxguest`, `driver/relaysource`,
`driver/relayvm`, `driver/resolvers`, `driver/winguest`, `ledger` and
`relaycfg` (a test in `cmd/warden-driver-vz` checks). buildwarden keeps a
frozen copy of the driver until its removal; changes are made here.

## Tests

`make test` runs the unit tests and the driver contract's static tier
against the driver built for the host: off an Apple Silicon Mac, the build
with the stand-ins for its bindings. The driver's own code runs in them
with VMs that are not real (`internal/vz/relayvm_unix_test.go`), so what only a
Mac shows is Virtualization.framework's. CI, on Linux only, runs `make lint` for
Linux, macOS and Windows, `make test`, `make assets` with `make test-assets`,
which checks the file the driver embeds, and `go mod tidy`. The cgo build, its
signature and the darwin-only tests run in native validation. On
Linux `make test` also runs the release workflow's own steps with stand-ins for
GitHub, Go and Apple's tools. A pull request labelled `release` also gets a dry
run of the release, whose build is the one job on a GitHub Mac: a test in
`tools/release` keeps every other job off them.

How `macos-vz` validates, in the item's worktrees at the pushed heads, with
no other `warden-driver-vz` on `PATH` and an image prepared in
`~/.cache/warden/images`:

1. Build: `make build`, `make test-assets` (which here also runs the embedded
   `warden-io`), `make test` (the darwin-only tests: live `reap`, the main
   goroutine) and `make lint`. `dist/warden-driver-vz` carries the
   entitlement (the profile's check); `dist/warden` carries none and was
   built without cgo (`go version -m`). `dist/warden driver list` shows `vz`
   at `dist/warden-driver-vz`, beside warden.
2. A build: `dist/warden build --driver vz` of a script that fetches over
   HTTPS runs to its end, `warden inspect` verifies its ledger, and
   `driver.json` names the driver, its digest and `found: beside-warden`.
3. Image prepare, the one case that needs `sudo`, with case 13's two
   directories: `sudo env PATH="<the driver's>:/usr/bin:/bin:/usr/sbin:/sbin"
   <warden's>/warden image prepare --driver vz` refreshes the active image in
   place, and a build from it as in case 13 passes with `prepared by warden
   dev` and prints the digest of `internal/vz/guestfiles/warden-io-darwin`. A
   session that cannot run `sudo` runs every other case first, leaves the two
   directories and gives the step back with that command, for Jeff to run in
   Terminal; the build after it needs no `sudo`.
4. Ends: `kill -9` of `warden` mid-build, after which the driver tears down
   by itself; `kill -9` of the driver alone, after which `warden` reaps; the
   driver stopped with `kill -STOP` and `warden` killed, after which `warden
   clean --driver vz` kills the `run` process and removes the work directory,
   and a second clean removes 0. After each, no `warden-driver-vz run`, no
   Virtualization.framework VM process of the build and no `warden-vz-<id>-*`
   is left (`ps -A -ww -o pid,ppid,lstart,args`), and no disk image of the
   build is attached (`hdiutil info`).
5. The suite, both tiers, the flags used recorded. The driver needs the relay's
   certificate in the output directory (DRV-92 of the driver contract), which the
   suite of the kit pin does not write yet. Until the pin has DRV-92, run it from a
   checkout of buildwarden that has: `make driver-conformance DRIVER=<this
   worktree>/dist/warden-driver-vz`, there. After that, `make driver-conformance` here.
6. Comparison: `doctor`, `image list`, `image verify` and case 2's output
   against buildwarden's `make build` at the pin on the same Mac (its warden
   and its copy of the driver): they differ only in paths, build IDs,
   digests, the bug address and the relay: the download line, its version and
   console in `relay.log`, and loopback resolvers, which this driver leaves
   out.
7. The build link: `make build-link`, which needs no `sudo` and no other
   macOS VM running, exits 0: no line fails and every case ran, a
   `relay-side` line being neither (the guide's "The build link", DRV-83).
   Its evidence directory, which it names last, is the step's.
8. The relay's release: a default build twice, with no relay in the cache
   (`~/Library/Caches/warden/relay`; the images are elsewhere, in
   `~/.cache/warden/images`) before the first: the first says `Downloading
   relay`, the second does not; `warden inspect` passes, and `relay.log` has
   `relay <version> started: mode vm` and no token. `relay_source`
   as a local copy of the release with `relay_verify = "manifest"` builds; with
   `relay_verify` naming a wrong `sha256:` it is refused before any VM boots.
   A copy whose initramfs is an empty file ends the build within seconds, with
   `the relay VM stopped before its relay started (its kernel panicked)`, the
   console's last lines and the path of `relay.log`, which shows one boot: one
   `] Kernel panic - not syncing` line, and nothing after its `---[ end Kernel
   panic`. A copy whose VM only resets itself, `dist/relay-vm-reset/release` of
   `make relay-vm-reset RELAY=<the local copy>`, ends it within seconds too,
   with `(it was reset and booted again)`; its `relay.log` has two `] Run /init
   as init process` lines. A third would be a boot the stop came too late for,
   and is recorded.
9. Throughput: one script that fetches one fixed payload over 8 HTTPS
   connections at once, run by this driver and by buildwarden's copy of it at
   the pin (case 6's), five times each. The medians are in the evidence; this
   driver's more than 1.5 times the copy's fails.
10. `[vm] upstream_allow` listing the Mac's LAN address: a listener there is
    reached and recorded; without it, the relay's `502`.
11. macOS's Local Network privacy: a build started from a launchd agent
    passes where the agent was given the permission; else it passes or ends
    with the Local Network error (the guide's "The relay"). Any other end
    fails.
12. The relay VM's size, as its kernel logs it. A build's `relay.log` mostly
    lacks those lines (the guide's "The relay"), so `make relay-vm-size
    RELAY=<case 8's local copy of the release>` makes another copy,
    `dist/relay-vm-size/release`, whose VM prints its kernel's whole log and
    powers off. A build with it as `relay_source` ends with `the relay VM
    stopped before its relay started (it powered off)`, and its `relay.log`
    has `Memory: <available>K/<the VM's memory>K available`, `smp: Brought up
    1 node, <n> CPUs`, and the command line with `<claim token>` and no token.
    With nothing set they are the release's memory (512 MiB is 524288K) and
    the default CPUs; with `relay_memory_mb = 1024` and `relay_cpus = 2`,
    1048576K and 2, and a build with those two and the driver's own release
    passes. `relay_memory_mb = 256` and a `relay_cpus` above
    what Virtualization.framework allows are each refused with no VM started,
    and `relay_cpus = 0` by `doctor`.
13. One file, without `sudo`:
    - After `make build`, copy the driver into an empty directory and `warden`
      into another, neither with a source tree above it. With `PATH` the
      driver's directory and `/usr/bin:/bin:/usr/sbin:/sbin`, so no `go`:
      `doctor` ends with `ok`; a build from the active image passes, with
      `warden inspect`, its script printing `shasum -a 256
      /usr/local/bin/warden-io`, the image's own; `driver.json` names that
      copy; and `image prepare` is refused for want of root, which it checks
      after its guest files. The driver's directory still holds one file.
    - The driver holds the file `make assets` made, whole: `python3 -c 'import
      sys; d, f = (open(p, "rb").read() for p in sys.argv[1:]); sys.exit(f not
      in d)' <the driver> internal/vz/guestfiles/warden-io-darwin` exits 0.
    - A driver made by plain `go build ./cmd/warden-driver-vz` is refused by
      `doctor`, a build and `image prepare` with `this warden-driver-vz was
      built without its guest files` and its fix, and again once signed as
      `make sign` signs, with no VM started.
    - Where case 3 waits for `sudo`, the embedded `warden-io` in a guest: clone
      the active image's directory (`cp -cR`) outside the cache, attach the
      clone's `disk.img` (`hdiutil attach -nobrowse`), copy
      `warden-io-darwin` over `usr/local/bin/warden-io` of its `Data` volume and
      this tree's boot script over `usr/local/bin/warden-boot` there (below),
      detach it, and build with `--image <the clone>/disk.img`: it passes and
      prints that file's digest. It stands in for no part of case 3, which
      alone shows the driver's own install. If macOS refuses the attach or the
      copy, record that and go on. Remove the clone. The boot script goes with
      the agent because an image prepared before it stopped passing `--ip` has
      one that a newer agent refuses. It is `wardenBootScript` in
      `internal/vz/image.go`, written over the file so that its mode stays:
      ``sed -n '/^const wardenBootScript = `/,/^`$/p' internal/vz/image.go | sed
      -e '1s/^[^`]*`//' -e '$d' > <the Data volume>/usr/local/bin/warden-boot``.
14. A release's file, without `sudo`, when the pull request has the label
    `release`: the artifact `release` of the dry run at the pushed head,
    downloaded as [`docs/releasing.md`](docs/releasing.md), "A dry run", says,
    its execute permission restored there. GitHub's Mac made it and started no
    VM with it.
    - `go tool driver-release check
      dist/release/registry-entry-vz-darwin-arm64.json
      dist/release/warden-driver-vz-darwin-arm64` passes and says that
      `describe was run`; the entry's `version` is `0.0.0-dryrun`.
    - `codesign --verify --strict` passes on that file, `codesign -d
      --entitlements -` shows the virtualization entitlement, `xcrun vtool
      -show-build` shows `minos 13.0`, and `LC_ALL=C grep -acF /Users/` finds 0
      lines of it: it does not hold the builder's paths.
    - Copied alone into an empty directory as `warden-driver-vz`, with case
      13's `PATH`: `doctor` ends with `ok`, and a build passes, with `warden
      inspect`, its `driver.json` naming that copy and its digest.

15. The relay's certificate trusted by macOS (the guide's "The relay's
    certificate in the macOS guest"), without `sudo` and unattended. Take the
    prepared image's digest first, `shasum -a 256` of its `disk.img`:
    - In a build from the active image, and in one from a clone of it that has a
      `warden-io` with the trust check put in as case 13 does, a script that first
      unsets every variable that names a certificate file reaches an HTTPS server
      through macOS's own trust: `nscurl https://example.com/` prints the page, and
      `go get rsc.io/quote@v1.5.2` (Go's archive fetched by `curl` from go.dev)
      succeeds. In the second build `security verify-cert -c <the certificate>`
      passes, and the System keychain has the certificate
      (`security find-certificate -a -Z`).
    - Trust made to fail stops the build and names it, with no script run: (a) a
      clone of the image whose directory `private/var/protected/trustd/private` on
      the Data volume was renamed: the driver's error, and no guest started; (b)
      `warden-io` with the check, started without the trust, as by the driver before
      this one (`47b7377`): `macOS does not trust the relay's certificate` in the
      build's output, exit 1.
    - Interrupted: with a loop that looks for `<work directory>/mnt` every 20 ms,
      `kill -INT` `warden` in one build, `kill -9` the driver in a second, and
      `kill -9` the driver's process group in a third, each as soon as the directory
      is there. After `warden` ended, and after `warden clean --driver vz` where it
      was killed too, `hdiutil info` lists no image of the build's, and no
      `warden-vz-*` directory and no process of case 4 is left.
    - Two builds one after the other, with `--no-compress` and the same `--output`,
      both pass with the first script: the second finds the first's certificate there
      and does not take it.
    - Two builds started together both pass: their clones have the same volume
      IDs, and may be attached at once.
    - The prepared image's digest is the one from the start.

## Working here

- `program/componentization` is the program trunk. It is not a trunk: it moves only by
  merged pull requests, and no agent pushes to it directly, force-pushes it or
  deletes it.
- Never push `main`, force-push, or delete a remote branch (FLOW-16, FLOW-17).
- Agent sessions are recorded only to `buildwarden/buildwarden-sessions` (FLOW-18):
  `.entire/settings.json` names it, and the `sessions-private` check enforces
  it.
