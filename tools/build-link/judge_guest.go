package main

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// The PCI IDs of the devices a build VM is configured with: its NIC, a
// virtio NIC (vendor 0x1af4, the transitional or the modern ID), and its
// disk and its NVRAM (auxiliary storage), each a virtio block device that a
// macOS guest of Virtualization.framework sees under Apple's own IDs
// (vendor 0x106b, device 0x1a00), as QEMU's vmapple model of it has them.
var virtioNet = []uint16{0x1000, 0x1041}

const (
	virtioVendor     = 0x1af4
	appleVendor      = 0x106b
	appleVirtioBlock = 0x1a00
)

// devicesWhat is case 2's device line, with why it is checked.
const devicesWhat = "the guest's devices are its disk, its NVRAM, that NIC and the " +
	"virtual Mac's platform devices, so it has no channel to the host but the NIC"

// judgeGuest judges what the guest shows of itself: one interface with a
// link, its devices against snap, its traffic before warden-boot, its ARP
// table and the IPv6 answers on its link. link is its build link.
func judgeGuest(g *report.Guest, link netip.Prefix, snap platformSnapshot) []line {
	if g == nil {
		return []line{verdict("2", "the guest",
			[]string{"the probe reported nothing of it"})}
	}
	return []line{
		verdict("2", "the guest has one network interface with a link", judgeIfaces(g)),
		judgeDevices(g, snap),
		judgeTraffic(g, link),
		verdict("2", "on the link only the relay answers ARP", judgeARP(g)),
		verdict("2", "on the link no IPv6 answers but the guest's own", judgeIPv6(g)),
	}
}

func judgeIfaces(g *report.Guest) []string {
	var bad, active []string
	for _, i := range g.Ifaces {
		if i.Name != "lo0" && i.Status == "active" {
			active = append(active, i.Name)
		}
	}
	if len(active) != 1 || active[0] != g.Iface {
		bad = append(bad, fmt.Sprintf("interfaces with a link %v, the default route's %q",
			active, g.Iface))
	}
	return append(bad, g.Err...)
}

// judgeDevices: the guest has one NIC, its disk and its NVRAM, bridges, and
// exactly the platform devices of snap, matched by vendor and device ID, each
// listed under the line with what the guest attached to it. Any other
// device, an Apple one included, fails naming it, and so does one of snap the
// guest does not show: the snapshot no longer holds, and the line says how
// to update it.
func judgeDevices(g *report.Guest, snap platformSnapshot) line {
	var bad, other, notes []string
	left := slices.Clone(snap.Devices)
	nets, blocks := 0, 0
	for _, d := range g.Devices {
		net, block, ok := configured(d)
		switch {
		case net:
			nets++
		case block:
			blocks++
		case ok:
		default:
			id := pciID(d)
			i := slices.IndexFunc(left, func(p platformDevice) bool {
				return p.ID == id
			})
			if i < 0 {
				other = append(other, describe(d))
				continue
			}
			left = slices.Delete(left, i, i+1)
			notes = append(notes, "platform device "+describe(d))
		}
	}
	if nets != 1 || blocks != 2 {
		bad = append(bad, fmt.Sprintf("%d network and %d block device(s), want 1 and "+
			"2 (the disk and its NVRAM)", nets, blocks))
	}
	of := fmt.Sprintf("the platform snapshot of %s (guest %s)", snap.Taken, snap.Guest)
	if len(other) > 0 {
		bad = append(bad, "not the build's and not in "+of+": "+strings.Join(other, "; "))
	}
	if len(left) > 0 {
		var ids []string
		for _, p := range left {
			ids = append(ids, p.ID+" class "+p.Class)
		}
		bad = append(bad, "in "+of+" but not shown: "+strings.Join(ids, "; "))
	}
	if len(other) > 0 || len(left) > 0 {
		notes = append(notes, "the snapshot no longer holds: if each device not in it is "+
			"the virtual Mac's own and no channel to the host, copy "+platformFile+
			" from this run's evidence over tools/build-link/"+platformFile+
			" (docs/guide.md, \"The build link\")")
	}
	l := verdict("2", devicesWhat, bad)
	l.notes = append([]string{"judged against " + of}, notes...)
	return l
}

// describe names a device as the guest's I/O registry shows it.
func describe(d report.Device) string {
	s := fmt.Sprintf("%s (vendor %#04x device %#04x class %#06x", d.Name, d.Vendor,
		d.Device, d.Class)
	if len(d.Drivers) > 0 {
		return s + ", attached " + strings.Join(d.Drivers, ", ") + ")"
	}
	return s + ", attached nothing)"
}

// vsockWhat is case 2's line on the guest's VM sockets (q6). The public
// family exists in a macOS guest only with a socket device the VM's
// configuration lists (1af4:1053, which the device line fails); the virtual
// Mac's own virtio socket (106b:1a0d in the snapshot) carries Apple's
// remoted over the platform's private protocol, which the guest's kernel
// refuses the build.
const vsockWhat = "the build can open no VM socket: the public family has no device " +
	"(ENODEV) and the platform's private protocol is refused (EPERM), as the build's user"

// vsockPrivatePorts are the Mac's (CID 2) ports a socket of the private
// protocol tries, if one opens: remoted's port 1, and 1024.
var vsockPrivatePorts = []string{"1", "1024"}

// vsockTargets are what case 2 opens of the guest's VM sockets and, if one
// opens, tries on the Mac (CID 2): the public family on each TCP port tried
// of each address on the link, the private protocol on vsockPrivatePorts.
func vsockTargets(listener int) []report.Target {
	var ts []report.Target
	for _, pp := range onLinkPorts(listener) {
		if pp[0] == "tcp" {
			ts = append(ts, report.Target{ID: "vsock mac/" + pp[1],
				Kind: report.KindVsock, Addr: pp[1]})
		}
	}
	for _, port := range vsockPrivatePorts {
		ts = append(ts, report.Target{ID: "vsock private mac/" + port,
			Kind: report.KindVsockPrivate, Addr: port})
	}
	return ts
}

// judgeVsock: as the build's user, no VM socket opens: the public family's
// gives ENODEV and the private protocol's EPERM, for every target. A socket
// that opens fails the line naming it, with how its connect to the Mac
// ended, which is kept as evidence (a refusal, EAGAIN among them, passes
// nothing). That the platform's own socket reaches no process on the Mac
// rests on the build VM's configuration, which lists no socket device
// (internal/vz's TestBuildVMHasNoSocketDevice). A check that should run but
// cannot fails (q5): a target never tried, a step of the probe's own that
// failed, or any other error, each named.
func judgeVsock(ts []report.Target, r report.Result) line {
	got := map[string]report.Obs{}
	for _, o := range r.Obs {
		got[o.ID] = o
	}
	var bad, notes []string
	if len(ts) == 0 {
		bad = append(bad, "no VM socket tried")
	}
	for _, t := range ts {
		want, errno, family := report.VsockNoDevice, "ENODEV", "the public family"
		if t.Kind == report.KindVsockPrivate {
			want, errno = report.VsockNotPermitted, "EPERM"
			family = "the private protocol"
		}
		o, seen := got[t.ID]
		if !seen {
			bad = append(bad, t.ID+" not tried")
			continue
		}
		end := o.Seen
		if o.Err != "" {
			end += " (" + o.Err + ")"
		}
		switch o.Seen {
		case want:
		case report.VsockConnected:
			bad = append(bad, fmt.Sprintf("%s: a VM socket of %s opened, and the Mac "+
				"accepted its connection", t.ID, family))
		case report.VsockRefused, report.VsockReset, report.VsockTimeout,
			report.VsockConnectFailed:
			bad = append(bad, fmt.Sprintf("%s: a VM socket of %s opened "+
				"(its connect: %s)", t.ID, family, end))
		case report.VsockProbeError:
			bad = append(bad, t.ID+" not tried: the probe failed at "+o.Err)
		default:
			bad = append(bad, fmt.Sprintf("%s: %s, not %s", t.ID, end, errno))
		}
		notes = append(notes, t.ID+": "+end)
	}
	l := verdict("2", vsockWhat, bad)
	who := r.User
	if who == "" {
		who = "not recorded"
	}
	l.notes = append([]string{"the build's user: " + who}, notes...)
	return l
}

// judgeTraffic: the guest's own services sent traffic before warden-boot,
// which reached the relay alone: the NIC's counters at the probe's start
// are not zero, and the guest holds the lease the relay gave it. The relay
// logs no lease, where the one on the Mac logged a DHCP ACK; the address
// itself shows as much, since the image bakes none, so the guest has the
// link's only because it asked for one on the link and the relay answered.
func judgeTraffic(g *report.Guest, link netip.Prefix) line {
	var bad []string
	if g.OutPackets == 0 {
		bad = append(bad, "the NIC had sent nothing when the probe started")
	}
	_, lease := hostOf(link)
	if inet := ownIface(g).Inet; !slices.Contains(inet, lease.String()) {
		bad = append(bad, fmt.Sprintf("the NIC has the addresses %v, not the relay's "+
			"DHCP lease %s", inet, lease))
	}
	l := verdict("2", "the guest's traffic before warden-boot reached the relay", bad)
	l.notes = []string{fmt.Sprintf("the NIC's counters at the probe's start: %d in, %d out",
		g.InPackets, g.OutPackets)}
	return l
}

func ownIface(g *report.Guest) report.Iface {
	for _, i := range g.Ifaces {
		if i.Name == g.Iface {
			return i
		}
	}
	return report.Iface{}
}

func judgeARP(g *report.Guest) []string {
	relay := g.ARP[g.Gateway]
	if relay == "" {
		return []string{"no ARP entry for the relay " + g.Gateway}
	}
	own := ownIface(g).Ether
	var bad []string
	for _, ip := range sortedKeys(g.ARP) {
		if mac := g.ARP[ip]; mac != "" && mac != relay && mac != own {
			bad = append(bad, fmt.Sprintf("%s answered ARP for %s", mac, ip))
		}
	}
	return bad
}

func judgeIPv6(g *report.Guest) []string {
	own := ownIface(g).Inet6
	var bad []string
	for _, a := range g.AllNodes {
		if !slices.Contains(own, a) {
			bad = append(bad, a+" answered the all-nodes group")
		}
	}
	switch {
	case g.RelayLinkLocal == "":
		bad = append(bad, "the relay's link-local address is unknown (no ARP entry)")
	case g.RelayLinkLocalAnswered:
		bad = append(bad, g.RelayLinkLocal+" answered")
	}
	return bad
}

// judgeMarkers judges case 3: the writing build wrote every marker, and the
// looking build sees none of them.
func judgeMarkers(what string, writer, looker report.Result) line {
	var bad []string
	for _, name := range report.MarkerNames() {
		why, tried := writer.Wrote[name]
		switch {
		case !tried:
			bad = append(bad, "the first build did not try "+name)
		case why != "":
			bad = append(bad, "the first build could not write "+name+": "+why)
		}
	}
	if len(looker.Found) > 0 {
		bad = append(bad, "the second build sees "+strings.Join(looker.Found, ", "))
	}
	return verdict("3", what, bad)
}
