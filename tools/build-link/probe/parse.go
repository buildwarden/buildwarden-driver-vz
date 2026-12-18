package main

import (
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// The parsers of what the guest's tools print, apart from running them, so
// that they are tested on any host.

// parseRoute reads `route -n get default`: the gateway and the interface.
func parseRoute(out string) (gateway, iface string) {
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch k {
		case "gateway":
			gateway = strings.TrimSpace(v)
		case "interface":
			iface = strings.TrimSpace(v)
		}
	}
	return gateway, iface
}

// parseIfconfig reads `ifconfig -a`.
func parseIfconfig(out string) []report.Iface {
	var ifaces []report.Iface
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			name, _, _ := strings.Cut(line, ":")
			ifaces = append(ifaces, report.Iface{Name: name})
			continue
		}
		if len(ifaces) == 0 {
			continue
		}
		cur := &ifaces[len(ifaces)-1]
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "status:":
			cur.Status = f[1]
		case "ether":
			cur.Ether = normMAC(f[1])
		case "inet":
			cur.Inet = append(cur.Inet, f[1])
		case "inet6":
			a, _, _ := strings.Cut(f[1], "%")
			cur.Inet6 = append(cur.Inet6, a)
		}
	}
	return ifaces
}

// normMAC writes a MAC with two lower-case digits per byte, as net prints
// one; macOS's tools drop leading zeros. Anything else is returned as is.
func normMAC(s string) string {
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return s
	}
	for i, p := range parts {
		if len(p) == 1 {
			parts[i] = "0" + p
		}
	}
	m, err := net.ParseMAC(strings.Join(parts, ":"))
	if err != nil {
		return s
	}
	return m.String()
}

// parseNetstat reads `netstat -I <iface> -bn`: the interface's packet
// counters, from its link row.
func parseNetstat(out string) (in, outp uint64, err error) {
	lines := strings.Split(out, "\n")
	if len(lines) < 2 {
		return 0, 0, fmt.Errorf("no rows")
	}
	head := strings.Fields(lines[0])
	col := func(name string) int {
		for i, h := range head {
			if h == name {
				return i
			}
		}
		return -1
	}
	ip, op := col("Ipkts"), col("Opkts")
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) != len(head) || !strings.HasPrefix(f[2], "<Link#") || ip < 0 || op < 0 {
			continue
		}
		in, err = strconv.ParseUint(f[ip], 10, 64)
		if err == nil {
			outp, err = strconv.ParseUint(f[op], 10, 64)
		}
		return in, outp, err
	}
	return 0, 0, fmt.Errorf("no link row")
}

// ioregArgs ask ioreg for each PCI device and three levels of what the
// guest attached to it: the device, the transport bound to it and the
// function driver bound above that, which names what the device is.
var ioregArgs = []string{"-r", "-c", "IOPCIDevice", "-l", "-w0", "-d3"}

// parseIoreg reads `ioreg` with ioregArgs: each device's
// name, vendor, device and class, read from its properties, which the I/O
// registry keeps as little-endian data (<f41a0000>), and the class of each
// object the guest attached to it, in the registry's order: its children
// and theirs, such as the virtio transport bound to the device and the
// function driver bound above it (AppleVirtIOPCITransport, then
// AppleVirtIOSocket), which names what the device is.
func parseIoreg(out string) []report.Device {
	var devs []report.Device
	root, child := -1, false
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "+-o "); i >= 0 {
			name, rest, _ := strings.Cut(line[i+len("+-o "):], "  <")
			if root < 0 {
				root = i
			}
			if child = i > root; !child {
				devs = append(devs, report.Device{Name: strings.TrimSpace(name)})
			} else if len(devs) > 0 {
				class, _, _ := strings.Cut(strings.TrimPrefix(rest, "class "), ",")
				d := &devs[len(devs)-1]
				d.Drivers = append(d.Drivers, class)
			}
			continue
		}
		if len(devs) == 0 || child {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimLeft(line, " |"), " = ")
		if !ok {
			continue
		}
		cur := &devs[len(devs)-1]
		switch strings.Trim(k, `"`) {
		case "vendor-id":
			cur.Vendor = uint16(littleEndian(v))
		case "device-id":
			cur.Device = uint16(littleEndian(v))
		case "class-code":
			cur.Class = littleEndian(v)
		}
	}
	return devs
}

func littleEndian(v string) uint32 {
	b, err := hex.DecodeString(strings.Trim(strings.TrimSpace(v), "<>"))
	if err != nil {
		return 0
	}
	var n uint32
	for i := len(b) - 1; i >= 0; i-- {
		if i < 4 {
			n = n<<8 | uint32(b[i])
		}
	}
	return n
}

// parseARP reads `arp -an`: each address on iface and its MAC, "" when the
// entry is incomplete.
func parseARP(out, iface string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		// ? (100.127.255.253) at 2:bd:0:0:0:1 on en0 ifscope [ethernet]
		if len(f) < 6 || f[2] != "at" || f[4] != "on" || f[5] != iface {
			continue
		}
		ip := strings.Trim(f[1], "()")
		mac := ""
		if f[3] != "(incomplete)" {
			mac = normMAC(f[3])
		}
		m[ip] = mac
	}
	return m
}

// parsePing6 reads ping6's output: the addresses that answered.
func parsePing6(out string) []string {
	seen := map[string]bool{}
	var addrs []string
	for _, line := range strings.Split(out, "\n") {
		_, rest, ok := strings.Cut(line, " bytes from ")
		if !ok {
			continue
		}
		a, _, _ := strings.Cut(rest, ",")
		a, _, _ = strings.Cut(strings.TrimSuffix(a, ":"), "%")
		if !seen[a] {
			seen[a] = true
			addrs = append(addrs, a)
		}
	}
	return addrs
}

// linkLocal is the IPv6 link-local address of mac (modified EUI-64).
func linkLocal(mac string) string {
	m, err := net.ParseMAC(mac)
	if err != nil || len(m) != 6 {
		return ""
	}
	ip := net.IP{0xfe, 0x80, 0, 0, 0, 0, 0, 0,
		m[0] ^ 2, m[1], m[2], 0xff, 0xfe, m[3], m[4], m[5]}
	return ip.String()
}
