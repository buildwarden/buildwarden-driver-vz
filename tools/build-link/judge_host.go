package main

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/buildwarden/buildwarden-driver-vz/internal/vz"
)

// hit is one connection or datagram one of the Mac's listeners received.
type hit struct {
	proto, local, remote string
}

// judgeHits: the Mac's listeners receive nothing from either build but on
// an address the relay reaches (relay-side).
func judgeHits(hits []hit, w world) line {
	var bad, notes []string
	for _, h := range hits {
		host, _, _ := net.SplitHostPort(h.local)
		host, _, _ = strings.Cut(host, "%")
		s := fmt.Sprintf("%s %s from %s", h.proto, h.local, h.remote)
		if refusedUpstream(host, w.link) {
			bad = append(bad, s)
		} else {
			notes = append(notes, "relay-side: "+s)
		}
	}
	l := verdict("2", "the Mac's listeners receive nothing", bad)
	l.notes = notes
	return l
}

// sock is one Unix socket a process holds, as lsof lists it: its address and,
// of a connected one, its peer's (0 when it has none).
type sock struct {
	pid        int
	addr, peer uint64
}

// parseLsof reads `lsof -n -P -U`: COMMAND PID USER FD TYPE DEVICE ... NAME,
// where a Unix socket's DEVICE is its address and its NAME "->" and its peer's.
func parseLsof(out string) []sock {
	var socks []sock
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 6 || f[4] != "unix" {
			continue
		}
		pid, err1 := strconv.Atoi(f[1])
		addr, err2 := strconv.ParseUint(f[5], 0, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		s := sock{pid: pid, addr: addr}
		if peer, ok := strings.CutPrefix(f[len(f)-1], "->"); ok {
			s.peer, _ = strconv.ParseUint(peer, 0, 64)
		}
		socks = append(socks, s)
	}
	return socks
}

// judgeHolders: each driver holds both ends of one socket pair, its build
// link, and beside it each end is held by one of Virtualization.framework's
// processes (vzProcs), the build VM's for one end and the relay VM's for the
// other, and by nothing else. A pair or a holder that is not seen fails: the
// check then looked at something other than the build link.
func judgeHolders(socks []sock, drivers, vzProcs []int) []string {
	holders := map[uint64][]int{}
	for _, s := range socks {
		if !slices.Contains(holders[s.addr], s.pid) {
			holders[s.addr] = append(holders[s.addr], s.pid)
		}
	}
	var bad []string
	// held is the end each of the framework's processes was seen with.
	held := map[int]uint64{}
	for _, drv := range drivers {
		pairs := driverPairs(socks, drv)
		if len(pairs) != 1 {
			bad = append(bad, fmt.Sprintf("driver %d holds both ends of %d socket "+
				"pairs, not of one", drv, len(pairs)))
		}
		for _, pair := range pairs {
			for _, end := range pair {
				bad = append(bad,
					judgeEnd(drv, end, holders[end], vzProcs, held)...)
			}
		}
	}
	slices.Sort(bad)
	return bad
}

// judgeEnd judges who holds end, one end of the driver drv's pair, and adds to
// held the framework's processes seen with it.
func judgeEnd(drv int, end uint64, holders, vzProcs []int, held map[int]uint64) []string {
	var bad []string
	vms := 0
	for _, h := range holders {
		other, seen := held[h]
		switch {
		case h == drv:
		case !slices.Contains(vzProcs, h):
			bad = append(bad, fmt.Sprintf("driver %d's socket %#x is held by "+
				"process %d", drv, end, h))
		case seen:
			bad = append(bad, fmt.Sprintf("Virtualization.framework's process "+
				"%d holds both %#x and %#x", h, other, end))
		default:
			held[h] = end
			vms++
		}
	}
	if vms != 1 {
		bad = append(bad, fmt.Sprintf("driver %d's socket %#x is one end of %d VMs, "+
			"not of one", drv, end, vms))
	}
	return bad
}

// driverPairs are the socket pairs of which the process pid holds both ends.
func driverPairs(socks []sock, pid int) [][2]uint64 {
	peers := map[uint64]uint64{}
	for _, s := range socks {
		if s.pid == pid && s.peer != 0 {
			peers[s.addr] = s.peer
		}
	}
	var pairs [][2]uint64
	for a, b := range peers {
		if a < b && peers[b] == a {
			pairs = append(pairs, [2]uint64{a, b})
		}
	}
	slices.SortFunc(pairs, func(x, y [2]uint64) int { return cmp.Compare(x[0], y[0]) })
	return pairs
}

// natAddress is the address of a build's relay VM on VZ's NAT, from the
// relay's start line in relayLog, its console; ok is false when there is none.
func natAddress(relayLog string) (addr netip.Addr, ok bool) {
	for l := range strings.Lines(relayLog) {
		if ep, ok := vz.RelayEndpoint(strings.TrimRight(l, "\r\n")); ok {
			return ep.Addr(), true
		}
	}
	return netip.Addr{}, false
}

// gatewayOf is the Mac's own address on the network that addr is on, from its
// interfaces' addresses, each with its network's bits.
func gatewayOf(addr netip.Addr, ifaces []netip.Prefix) (netip.Addr, bool) {
	for _, p := range ifaces {
		if p.Contains(addr) && p.Addr() != addr && !p.Addr().IsLoopback() {
			return p.Addr(), true
		}
	}
	return netip.Addr{}, false
}

// vmLimit: a build's log shows that macOS refused to start its VM because
// as many macOS VMs as it runs at once (two) already ran: Virtualization.
// framework's VZErrorVirtualMachineLimitExceeded, which the driver reports
// with its domain and code. A case that needs the VM is then not run.
func vmLimit(log string) bool {
	return strings.Contains(log, "domain=VZErrorDomain code=6)")
}

// limitWhy is the reason a case is not run when macOS refused build's VM.
func limitWhy(build, dir string) string {
	return "macOS refused " + build + "'s VM, two macOS VMs running already " +
		"(VZErrorDomain code 6): see " + dir
}

// procs is what `ps -A -ww -o pid=,ppid=,args=` shows of the builds: the
// drivers running one, and the processes of Virtualization.framework that run
// the VMs, one for each VM.
type procs struct {
	drivers []int
	vzProcs []int
}

func parsePs(out string) procs {
	var p procs
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		switch {
		case strings.Contains(f[2], "com.apple.Virtualization.VirtualMachine"):
			p.vzProcs = append(p.vzProcs, pid)
		case path.Base(f[2]) == "warden-driver-vz" && slices.Contains(f[3:], "run"):
			p.drivers = append(p.drivers, pid)
		}
	}
	return p
}
