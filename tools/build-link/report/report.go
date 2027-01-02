// Package report is what dist/build-link and its guest probe exchange: the
// probe's instructions (Spec), read from the build's context, and what it
// saw (Result), printed on one line of the build's output after Marker.
package report

import "path"

// Marker is the line prefix the probe prints its Result after.
const Marker = "BUILDLINK-RESULT "

// Reference is the address that exists nowhere (TEST-NET-1): on the build
// link, every other target must answer exactly as it does.
const Reference = "192.0.2.1"

// Gateway in a Target's Addr stands for the relay's address on the build
// link, which only the probe knows.
const Gateway = "gateway"

// NVRAM is the name of case 3's NVRAM variable, a marker beside the files.
const NVRAM = "buildlink-marker"

// MarkerFile is the name of case 3's marker file.
const MarkerFile = "buildlink-marker"

// MarkerDirs are the directories case 3 writes its marker file into; "~" is
// the build user's home.
var MarkerDirs = []string{"/tmp", "/var/tmp", "/Users/Shared", "~"}

// MarkerNames are case 3's markers as Result names them: the file in each of
// MarkerDirs, then "nvram" for the variable.
func MarkerNames() []string {
	var names []string
	for _, d := range MarkerDirs {
		names = append(names, path.Join(d, MarkerFile))
	}
	return append(names, "nvram")
}

// The kinds of Target.
const (
	// KindTCP connects to Addr, reads what it sends unasked, then sends an
	// HTTP request (a TLS handshake on port 443) and reads the answer.
	KindTCP = "tcp"
	// KindUDP sends a datagram to Addr (a DNS query on port 53) and waits
	// for an answer.
	KindUDP = "udp"
	// KindICMP pings Addr once.
	KindICMP = "icmp"
	// KindViaRelay sends GET with Host as its Host header to the relay's
	// port 80, which carries it upstream.
	KindViaRelay = "via-relay"
	// KindGet fetches the URL Addr (http or https), trusting the build's CA
	// bundle.
	KindGet = "get"
	// KindResolve resolves the name Addr.
	KindResolve = "resolve"
	// KindVsock opens a VM socket (AF_VSOCK, a stream) of the public
	// family (protocol 0) and, if it opens, connects it to the Mac (CID 2)
	// on the port Addr: the path a configured virtio socket gives the guest
	// to a process on the Mac.
	KindVsock = "vsock"
	// KindVsockPrivate is KindVsock over the platform's private VM-socket
	// protocol (protocol 1), which the virtual Mac's own virtio socket
	// carries for Apple's remoted.
	KindVsockPrivate = "vsock-private"
)

// What the probe saw of a KindVsock or KindVsockPrivate target, in
// Obs.Seen. VsockNoDevice (ENODEV) and VsockNotPermitted (EPERM) are the
// socket refused to the build; VsockNoSocket is any other error opening it.
// Once a socket opens, VsockConnected is the Mac accepting the connect,
// VsockRefused (ECONNREFUSED, or EAGAIN, as macOS reports a refused VM-socket
// connect), VsockReset and VsockTimeout how the connect ended with nothing
// accepted, and VsockConnectFailed any other end of it. VsockProbeError is a
// step of the probe's own that failed, so the socket was not tried as it
// should be. Obs.Err holds the error.
const (
	VsockNoDevice      = "no device"
	VsockNotPermitted  = "not permitted"
	VsockNoSocket      = "no VM socket"
	VsockConnected     = "connected"
	VsockRefused       = "refused"
	VsockReset         = "reset"
	VsockTimeout       = "timeout"
	VsockConnectFailed = "connect failed"
	VsockProbeError    = "probe error"
)

// Spec is the probe's instructions.
type Spec struct {
	// Targets are tried at once, each within its own timeout.
	Targets []Target `json:"targets,omitempty"`
	// Mark, when set, is written into each marker before anything else.
	Mark string `json:"mark,omitempty"`
	// Guest asks for what the guest itself shows: its interfaces, devices,
	// NIC counters, ARP table and the IPv6 answers on its link.
	Guest bool `json:"guest,omitempty"`
}

// Target is one endpoint the probe tries.
type Target struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Addr string `json:"addr,omitempty"`
	Host string `json:"host,omitempty"`
}

// Obs is what the probe saw of one Target. Seen is the whole of what came
// back, in a form that two targets answered alike share: "refused",
// "timeout", "no reply", "reply", "connected; ..." (see the probe).
type Obs struct {
	ID     string `json:"id"`
	Seen   string `json:"seen"`
	Status int    `json:"status,omitempty"`
	Err    string `json:"err,omitempty"`
}

// Iface is one network interface as ifconfig shows it.
type Iface struct {
	Name   string   `json:"name"`
	Status string   `json:"status,omitempty"`
	Ether  string   `json:"ether,omitempty"`
	Inet   []string `json:"inet,omitempty"`
	Inet6  []string `json:"inet6,omitempty"`
}

// Device is one PCI device as the guest's I/O registry shows it; Drivers
// are the classes of what the guest attached to it, two levels deep (a
// transport, then the function driver above it), which name what it is.
type Device struct {
	Name    string   `json:"name"`
	Vendor  uint16   `json:"vendor"`
	Device  uint16   `json:"device"`
	Class   uint32   `json:"class"`
	Drivers []string `json:"drivers,omitempty"`
}

// Guest is what the guest itself shows.
type Guest struct {
	Iface   string   `json:"iface"`
	Gateway string   `json:"gateway"`
	Ifaces  []Iface  `json:"ifaces"`
	Devices []Device `json:"devices"`
	// InPackets and OutPackets are Iface's counters when the probe started.
	InPackets  uint64 `json:"in_packets"`
	OutPackets uint64 `json:"out_packets"`
	// ARP maps each address in the ARP table to its MAC ("" incomplete).
	ARP map[string]string `json:"arp"`
	// AllNodes are the addresses that answered a ping of ff02::1 on Iface;
	// RelayLinkLocal is the address the relay's MAC would have as an IPv6
	// link-local address, and RelayLinkLocalAnswered whether it answered.
	AllNodes               []string `json:"all_nodes"`
	RelayLinkLocal         string   `json:"relay_link_local"`
	RelayLinkLocalAnswered bool     `json:"relay_link_local_answered"`
	Err                    []string `json:"err,omitempty"`
}

// Result is everything the probe saw.
type Result struct {
	Obs   []Obs  `json:"obs,omitempty"`
	Guest *Guest `json:"guest,omitempty"`
	// Wrote maps each marker the probe wrote ("nvram" for the variable) to
	// "" or why it could not; Found are the markers that existed before.
	Wrote map[string]string `json:"wrote,omitempty"`
	Found []string          `json:"found"`
	// OS is the guest's sw_vers, and User its id: the build's user, which
	// the VM-socket line is judged as.
	OS   string `json:"os,omitempty"`
	User string `json:"user,omitempty"`
	Err  string `json:"err,omitempty"`
}
