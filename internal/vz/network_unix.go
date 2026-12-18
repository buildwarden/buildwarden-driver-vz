//go:build unix

package vz

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/buildwarden/buildwarden/driver/buildlink"
)

// NewVirtualNetwork creates a Unix datagram socket pair for the isolated
// link between the build VM and its relay, addressed as link. Both ends are
// close-on-exec, so no process the driver starts inherits either: the relay
// gets its end as fd 3 alone (TakeRelayEnd), and the build's end stays the
// driver's, for Virtualization.framework (BuildSocketFD).
func NewVirtualNetwork(link buildlink.Link) (*VirtualNetwork, error) {
	// SOCK_DGRAM preserves message boundaries (each message = one Ethernet
	// frame). macOS has no SOCK_CLOEXEC, so the pair is made and marked
	// close-on-exec under ForkLock, as the standard library makes its own
	// descriptors: a fork in between would otherwise inherit both ends.
	syscall.ForkLock.RLock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("creating socket pair: %w", err)
	}

	return &VirtualNetwork{
		BuildSocketFD: fds[0],
		RelaySocketFD: fds[1],
		Subnet:        subnetOf(link),
	}, nil
}

// TakeRelayEnd hands the relay's end of the socket pair to the caller, as
// a file for the relay process to inherit (exec.Cmd.ExtraFiles), and the
// VirtualNetwork gives it up: Close no longer closes it. The caller closes
// the file once the relay has started, so that from then on the relay alone
// holds that end. It can be taken once.
func (vn *VirtualNetwork) TakeRelayEnd() (*os.File, error) {
	if vn.RelaySocketFD < 0 {
		return nil, errors.New("the relay's end of the socket pair was already taken")
	}
	f := os.NewFile(uintptr(vn.RelaySocketFD), "relay-socket")
	vn.RelaySocketFD = -1
	return f, nil
}

// Close releases the socket pair file descriptors the VirtualNetwork still
// holds: the build's end, and the relay's unless it was taken.
func (vn *VirtualNetwork) Close() error {
	var firstErr error
	for _, fd := range []*int{&vn.BuildSocketFD, &vn.RelaySocketFD} {
		if *fd < 0 {
			continue
		}
		if err := syscall.Close(*fd); err != nil && firstErr == nil {
			firstErr = err
		}
		*fd = -1
	}
	return firstErr
}
