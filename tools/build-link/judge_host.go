package main

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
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

// sock is one Unix socket a process holds, as lsof lists it.
type sock struct {
	pid  int
	fd   string
	addr string
}

// parseLsof reads `lsof -n -P -U`: COMMAND PID USER FD TYPE DEVICE ...,
// where a Unix socket's DEVICE is its address.
func parseLsof(out string) []sock {
	var socks []sock
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 6 || f[4] != "unix" {
			continue
		}
		pid, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		socks = append(socks, sock{pid: pid, fd: f[3], addr: f[5]})
	}
	return socks
}

// judgeHolders: each relay alone holds every Unix socket it has, its end
// of its pair among them; no other relay or driver holds a socket of a
// driver's, whose build end only Virtualization.framework's processes
// (vzProcs) hold beside it. relays maps each relay's PID to its driver's.
func judgeHolders(socks []sock, relays map[int]int, vzProcs []int) []string {
	holders := map[string][]int{}
	for _, s := range socks {
		if !slices.Contains(holders[s.addr], s.pid) {
			holders[s.addr] = append(holders[s.addr], s.pid)
		}
	}
	var bad []string
	for relay, drv := range relays {
		own := 0
		for _, s := range socks {
			switch s.pid {
			case relay:
				own++
				bad = append(bad, relaySocket(s, holders[s.addr])...)
			case drv:
				bad = append(bad,
					driverSocket(s, holders[s.addr], relays, vzProcs)...)
			}
		}
		if own == 0 {
			bad = append(bad, fmt.Sprintf("relay %d holds no Unix socket", relay))
		}
	}
	slices.Sort(bad)
	return bad
}

func relaySocket(s sock, holders []int) []string {
	if len(holders) == 1 {
		return nil
	}
	holders = slices.Sorted(slices.Values(holders))
	return []string{fmt.Sprintf("relay %d's socket %s (fd %s) is held by %v", s.pid,
		s.addr, s.fd, holders)}
}

func driverSocket(s sock, holders []int, relays map[int]int, vzProcs []int) []string {
	var bad []string
	for _, h := range holders {
		if h == s.pid || slices.Contains(vzProcs, h) {
			continue
		}
		_, isRelay := relays[h]
		who := "process"
		if isRelay {
			who = "relay"
		}
		bad = append(bad, fmt.Sprintf("driver %d's socket %s (fd %s) is held by %s %d",
			s.pid, s.addr, s.fd, who, h))
	}
	return bad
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

// procs is what `ps -A -ww -o pid=,ppid=,args=` shows of the builds: each
// host relay's driver (its parent) and claim port, and the processes of
// Virtualization.framework that run the VMs.
type procs struct {
	relays  map[int]int
	claims  map[int]int
	vzProcs []int
}

func parsePs(out string) procs {
	p := procs{relays: map[int]int{}, claims: map[int]int{}}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		switch {
		case strings.Contains(f[2], "com.apple.Virtualization.VirtualMachine"):
			p.vzProcs = append(p.vzProcs, pid)
		case strings.Contains(f[2], "/warden-relay-") && slices.Contains(f, "--mode=host"):
			p.relays[pid] = ppid
			for _, a := range f[3:] {
				if v, ok := strings.CutPrefix(a, "--claim-addr="); ok {
					_, port, _ := net.SplitHostPort(v)
					p.claims[pid], _ = strconv.Atoi(port)
				}
			}
		}
	}
	return p
}
