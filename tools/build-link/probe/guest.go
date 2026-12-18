//go:build darwin

package main

import (
	"os/exec"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

func defaultRoute() (gateway, iface string) {
	out, _ := exec.Command("route", "-n", "get", "default").Output()
	return parseRoute(string(out))
}

// guestBefore reads what the guest shows before the probe sends anything:
// its route, interfaces, devices and the NIC's counters.
func guestBefore() *report.Guest {
	g := &report.Guest{}
	g.Gateway, g.Iface = defaultRoute()
	if g.Iface == "" {
		g.Err = append(g.Err, "no default route")
	}
	if out, err := exec.Command("ifconfig", "-a").Output(); err == nil {
		g.Ifaces = parseIfconfig(string(out))
	} else {
		g.Err = append(g.Err, "ifconfig: "+err.Error())
	}
	out, err := exec.Command("ioreg", "-r", "-c", "IOPCIDevice", "-l", "-w0", "-d2").Output()
	if err == nil {
		g.Devices = parseIoreg(string(out))
	} else {
		g.Err = append(g.Err, "ioreg: "+err.Error())
	}
	if g.Iface != "" {
		out, err := exec.Command("netstat", "-I", g.Iface, "-bn").Output()
		if err == nil {
			g.InPackets, g.OutPackets, err = parseNetstat(string(out))
		}
		if err != nil {
			g.Err = append(g.Err, "netstat: "+err.Error())
		}
	}
	return g
}

// guestAfter reads, once the targets were tried, the ARP table and what
// answers on the link over IPv6: the all-nodes group, and the address the
// relay would have there.
func guestAfter(g *report.Guest) {
	out, _ := exec.Command("arp", "-an").Output()
	g.ARP = parseARP(string(out), g.Iface)
	if g.Iface == "" {
		return
	}
	out, _ = exec.Command("ping6", "-n", "-c", "3", "ff02::1%"+g.Iface).CombinedOutput()
	g.AllNodes = parsePing6(string(out))
	if mac := g.ARP[g.Gateway]; mac != "" {
		g.RelayLinkLocal = linkLocal(mac)
		err := exec.Command("ping6", "-n", "-c", "2",
			g.RelayLinkLocal+"%"+g.Iface).Run()
		g.RelayLinkLocalAnswered = err == nil
	} else {
		g.Err = append(g.Err, "no ARP entry for the gateway "+g.Gateway)
	}
}
