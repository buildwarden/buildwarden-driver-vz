package main

import (
	"fmt"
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

// judgeGuest judges what the guest shows of itself: one interface with a
// link, its devices, its traffic before warden-boot, its ARP table and the
// IPv6 answers on its link.
func judgeGuest(g *report.Guest, relayLog string) []line {
	if g == nil {
		return []line{verdict("2", "the guest",
			[]string{"the probe reported nothing of it"})}
	}
	return []line{
		verdict("2", "the guest has one network interface with a link", judgeIfaces(g)),
		verdict("2", "the guest's devices are its disk and that NIC alone",
			judgeDevices(g)),
		judgeTraffic(g, relayLog),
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

func judgeDevices(g *report.Guest) []string {
	var bad []string
	nets, blocks := 0, 0
	for _, d := range g.Devices {
		switch {
		case d.Vendor == virtioVendor && slices.Contains(virtioNet, d.Device):
			nets++
		case d.Vendor == appleVendor && d.Device == appleVirtioBlock:
			blocks++
		case d.Vendor != virtioVendor && d.Class>>16 == 0x06:
			// A bridge of the virtual platform's own.
		default:
			s := fmt.Sprintf("%s (vendor %#04x device %#04x class %#06x", d.Name,
				d.Vendor, d.Device, d.Class)
			if len(d.Drivers) > 0 {
				s += ", attached " + strings.Join(d.Drivers, ", ")
			}
			bad = append(bad, s+")")
		}
	}
	if nets != 1 || blocks != 2 {
		bad = append([]string{fmt.Sprintf("%d network and %d block device(s), want 1 and "+
			"2 (the disk and its NVRAM)", nets, blocks)}, bad...)
	}
	return bad
}

// judgeTraffic: the guest's own services sent traffic before warden-boot,
// which reached the relay alone: the NIC's counters at the probe's start
// are not zero, and the relay's log shows the DHCP lease it gave.
func judgeTraffic(g *report.Guest, relayLog string) line {
	var bad []string
	if g.OutPackets == 0 {
		bad = append(bad, "the NIC had sent nothing when the probe started")
	}
	if !strings.Contains(relayLog, "DHCP ACK") {
		bad = append(bad, "relay.log shows no DHCP lease")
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
