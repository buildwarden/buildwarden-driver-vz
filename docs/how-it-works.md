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
        cgo, one built without its guest files (make build embeds them),
        and one without the virtualization entitlement
    read the relay's five keys, and refuse a size of its VM that
        Virtualization.framework does not allow on this Mac; nothing is
        downloaded (the probe and doctor stop here with the checks below)
    refuse an image that is not prepared or whose stamp is not current, a
        build link a host interface holds, and a Mac with no resolver its
        relay VM can use (loopback, link-local and build-link ones are not)
    write the state file: this process's ID, start time and executable,
        and the resolved temporary root, before anything is created
    make the work directory warden-vz-<id>-* under that root
    describe the build environment; clone the disk and the NVRAM
    relay := the linux-vm/v1 entry of relay_source for arm64, copied into the
        work directory and checked as relay_verify says
    size := the relay VM's memory and CPUs, from the keys and the release
        -> or refuse, before any VM
    the build link: a socket pair made for the build, both ends
        close-on-exec, each with a send buffer of 256 KiB and a receive
        buffer of 1 MiB; no child of the driver inherits either
    the relay VM: the release's kernel and initramfs, the command line
        console=hvc0 panic=0 warden.claim_token=<token>; its first NIC one
        end of the pair, its second on Virtualization.framework's NAT; an
        entropy source; its console, with the token replaced ->
        <output>/relay.log, and standard error with -v
    wait up to 90 s for the relay's start line on the console, which has its
        address on the NAT -> the claim endpoint <address>:8301
    connect to it, again until it accepts, for up to 90 s, and send nothing;
        "no route to host" and nothing else for 10 s, or at the end -> the
        Local Network error
    beside this, until the VM stops, watch its console for the end of its one
        boot, since Virtualization.framework boots a VM that resets again and
        reports nothing: a kernel panic, whose kernel stays where it is
        (panic=0) and is given 1 s to print its trace; a restart the kernel
        announces; the kernel starting its init a second time -> stop the VM
    the relay VM stops during either wait -> the build ends with how, and
        with its console's last lines
    report the relay to warden, which claims it; a relay VM that stops then or
        later, but by the stop below -> report it exited, with the same, and
        warden cancels the claim or fails the build
    the certificate := <output>/ca.cert.pem, which warden writes before it says
        claimed (DRV-92); none, or still the one that was there before the relay
        was reported, an earlier build's -> no guest boots, the build ends with it
    the relay's certificate a trusted root of the guest, in the build's clone of
        the disk alone; the prepared image is never written:
        attach the clone, its volumes under <work directory>/mnt
        write macOS's trust file for this one certificate into the Data volume,
            private/var/protected/trustd/private/Admin.plist, in place of
            one that the image has (and say so)
        detach it, asking again for 5 s while the Mac still reads it
        any of it fails -> detach by force, no guest boots, the build ends
            with what failed; a disk that stays attached is left, with the
            work directory it is in
    warden's stop since the claim -> the relay VM stops, no guest boots; the
        steps above end first, so that the clone is detached
    the build VM: the build's clones of the disk and the NVRAM, the
        image's platform files (read only), the pair's other end; no shared
        directory, NAT or other device but the virtual Mac platform's own
        (docs/guide.md, "The build link")
    report the environment started; wait for warden's stop
    stop the build VM, then the relay VM; close both ends; remove the work
        directory

vz image-prepare (sudo warden image prepare --driver vz):
    refuse the host and the driver as run does, and then a user who is not
        root, before any download
    restore the source's image, or refresh one that is prepared: write the
        LaunchDaemon, the boot script and the warden-io the driver embeds
        into its disk, the only copy the driver knows
    record the image and its link-channel stamp; make it the active image

vz reap <id> (warden clean, and warden after it kills a driver):
    no state file -> removed 0: run made nothing
    off macOS, a state naming a process -> an error: nothing is looked up
    the run process: alive with the recorded start time and executable ->
        SIGKILL, wait up to 10 s; the ID reused by another process -> left
        both VMs run in that process's Virtualization.framework session,
        and end with it
    the work directories warden-vz-<id>-* under the recorded root -> removed;
        first, in one with a mnt directory, wait for a hdiutil that still
        attaches the clone, and detach the clone by force
    -> removed: one for each; what cannot be looked up, killed or removed
       is an error naming it, and the build's record is kept
```

The steps every VM driver shares (the base image and its link-channel stamp, the
relay's resolvers, and the relay and build VM on the build link) are told in
BuildWarden's
[How It Works](https://buildwarden.github.io/buildwarden/concepts/overview.html#vm-drivers-driverqemu-driverhyperv-drivervz-driverfirecracker).
