package vz

import (
	"net"

	"github.com/buildwarden/buildwarden/driver/buildlink"
)

// VirtualNetwork is the build link: a Unix datagram socket pair whose two ends
// are the two VMs' network devices (VZFileHandleNetworkDeviceAttachment). The
// build VM gets one end as its sole NIC (no shared directories, no NAT, no
// other devices), and the relay VM the other, beside its NIC on
// Virtualization.framework's NAT.
//
// Topology:
//
//	Build VM (macOS) ←—virtio-net—→ [socket pair] ←—virtio-net—→ Relay VM (Linux)
//	                  (sole NIC)                                  ↕ (NAT)
//	                                                            Internet
//
// Isolation guarantees:
//   - Build VM has exactly one network interface (the socketpair)
//   - No virtio-fs, no shared directory, no clipboard, no NAT
//   - All communication (context, CA, artifacts, signals) goes through the
//     relay's HTTP API over the socketpair
//   - NAT guard: createMacOSVM refuses to combine socketpair + NAT
//   - Both ends are close-on-exec and the driver's alone, which it gives
//     Virtualization.framework and no process it starts
type VirtualNetwork struct {
	// BuildSocketFD is the file descriptor for the build VM's network device.
	BuildSocketFD int
	// RelaySocketFD is the file descriptor for the relay VM's first network
	// device.
	RelaySocketFD int

	// Subnet holds the IP allocation for this network.
	Subnet NetworkSubnet
}

// NetworkSubnet defines the IP addressing for the isolated network.
type NetworkSubnet struct {
	RelayIP net.IP
	BuildIP net.IP
	Netmask net.IPMask
	Gateway net.IP // = RelayIP (relay is the gateway for build VM)
}

// subnetOf is the addressing of a build link.
func subnetOf(link buildlink.Link) NetworkSubnet {
	relay := net.IP(link.Relay.AsSlice())
	return NetworkSubnet{
		RelayIP: relay,
		BuildIP: net.IP(link.Guest.AsSlice()),
		Netmask: net.CIDRMask(link.Net.Bits(), 32),
		Gateway: relay,
	}
}

// NewVirtualNetwork and (*VirtualNetwork).Close are implemented per-platform:
// the Unix datagram socket pair backing the isolated link is a Unix-only
// mechanism (see network_unix.go). On Windows the vz driver is unavailable
// (Apple Virtualization.framework is macOS-only), so the Windows variant in
// network_windows.go returns an error.
