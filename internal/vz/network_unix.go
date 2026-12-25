//go:build unix

package vz

import (
	"fmt"
	"syscall"

	"github.com/buildwarden/buildwarden/driver/buildlink"
)

// NewVirtualNetwork creates a Unix datagram socket pair for the isolated
// link between the build VM and its relay VM, addressed as link. Both ends
// are close-on-exec, so no process the driver starts inherits either: they
// stay the driver's, for Virtualization.framework. Both have the buffers of
// linkSendBuffer and linkReceiveBuffer.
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

	vnet := &VirtualNetwork{
		BuildSocketFD: fds[0],
		RelaySocketFD: fds[1],
		Subnet:        subnetOf(link),
	}
	for _, fd := range fds {
		if err := setLinkBuffers(fd); err != nil {
			_ = vnet.Close()
			return nil, err
		}
	}
	return vnet, nil
}

// The socket buffers of each end, in bytes. A frame that finds the other end's
// buffer full is lost, and macOS's defaults (2048 and 4096) hold hardly one.
const (
	linkSendBuffer    = 256 << 10
	linkReceiveBuffer = 1 << 20
)

func setLinkBuffers(fd int) error {
	err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_SNDBUF,
		linkSendBuffer)
	if err == nil {
		err = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF,
			linkReceiveBuffer)
	}
	if err != nil {
		return fmt.Errorf("setting the build link's socket buffers: %w", err)
	}
	return nil
}

// Close releases the socket pair, once both VMs have stopped.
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
