# How it works

The vz driver's flow, as pseudocode: what it does, in what order, and what it
talks to. It is kept in step with the code: a change to the driver's flow
updates its pseudocode here in the same change. The rest of BuildWarden,
`warden`, the session and collector, the relay, `warden-io` and the steps
every VM driver shares (the base image, the link-channel stamp, the relay's
resolvers, the build link), is in BuildWarden's
[How It Works](https://buildwarden.github.io/buildwarden/concepts/overview.html).

## vz (`internal/vz`, `cmd/warden-driver-vz`)

vz is the binary `cmd/warden-driver-vz`, the kit's `drivercmd.Main` over
`vz.Command()`, with the main thread locked on darwin/arm64 for
Virtualization.framework; it is built with cgo and signed with the
virtualization entitlement, and warden is neither.

```
vz run (warden-driver-vz, one process per build):
    refuse a host that is not Apple Silicon macOS, a driver built without
        cgo, and a driver without the virtualization entitlement
    write the state file: this process's ID, start time and executable,
        and the resolved temporary root, before anything is created
    make the work directory warden-vz-<id>-* under that root
    the steps below; the host relay is the kit's relay source (the relay
        built for darwin/arm64, beside the driver, else the per-tree cache,
        else built): resolve it, verify it, copy it into the work directory
        as warden-relay-<id>, sign the copy ad hoc, start it
    the build link is a socket pair made for the build, both ends
        close-on-exec, so no child of the driver (codesign, a go build of
        the relay) inherits either: the relay starts with its end as fd 3
        and no other end; once it has started the driver closes its copy,
        so the relay alone holds that end, and the driver alone the
        build's, which is the build VM's only device to the network
    the build VM: the build's clones of the disk and the NVRAM, the
        image's platform files (read only), that end; no shared directory,
        NAT or other device but the virtual Mac platform's own
        (docs/guide.md, "The build link")

vz reap <id> (warden clean, and warden after it kills a driver):
    no state file -> removed 0: run made nothing
    off macOS, a state naming a process -> an error: nothing is looked up
    the run process: alive with the recorded start time and executable ->
        SIGKILL, wait up to 10 s; the ID reused by another process -> left
    the relay: every process whose executable is the build's own copy,
        warden-relay-<id> in a work directory of the build -> SIGKILL, wait
    the work directories warden-vz-<id>-* under the recorded root -> removed
    -> removed: one for each; what cannot be looked up, killed or removed
       is an error naming it, and the build's record is kept
```

"The steps below" are the VM drivers' steps in BuildWarden's
[How It Works](https://buildwarden.github.io/buildwarden/concepts/overview.html#vm-drivers-driverqemu-driverhyperv-drivervz-driverfirecracker):
the base image and its link-channel stamp, the relay's resolvers, and the
relay and build VM on the build link. A driver built from this repository is
not in a BuildWarden source tree, so its relay is the one beside it in
`dist/`, which `make build` puts there.
