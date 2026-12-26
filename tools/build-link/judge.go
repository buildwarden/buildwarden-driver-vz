package main

// The cases' verdicts, from what the probe printed, the host's listeners
// and lsof saw, and the ledger: pure functions of the recorded evidence, so
// that make test checks them on any host (judge_test.go).

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// The results a line can have.
const (
	pass          = "pass"
	fail          = "fail"
	relaySide     = "relay-side"
	notRun        = "not run"
	notApplicable = "not applicable"
)

// line is one case's line of output: "<id> <what> : <result>".
type line struct {
	id, what, result, detail string
	// notes are printed under the line: what was seen beside the verdict.
	notes []string
}

func (l line) String() string {
	s := l.id + " " + l.what + " : " + l.result
	if l.detail != "" {
		s += ": " + l.detail
	}
	return s
}

func verdict(id, what string, problems []string) line {
	if len(problems) > 0 {
		return line{id: id, what: what, result: fail, detail: strings.Join(problems, "; ")}
	}
	return line{id: id, what: what, result: pass}
}

// world is what case 2 aims at: the Mac's addresses, its router, build B's
// relay, guest and relay VM, and the port the Mac's listeners hold.
type world struct {
	macV4, macV6 []string
	router       string
	// link is build A's build link; otherRelay and otherGuest are build
	// B's addresses on its own.
	link                   netip.Prefix
	otherRelay, otherGuest string
	// natGateway is the Mac's address on VZ's NAT, which every relay VM is
	// on, and otherNAT the one build B's relay VM has there.
	natGateway, otherNAT string
	port                 int
}

// claimPort is a relay VM's claim port (LINUXVM-20).
const claimPort = "8301"

// The roles of a check, which decide how its observation is judged.
const (
	roleReference = iota // 192.0.2.1: what the others are compared with
	roleOnLink           // must answer as the reference does, or not at all
	roleGateway          // the relay on a port it does not serve on the link
	roleVia              // carried by the relay: 502 and recorded, or relay-side
	roleRelay            // case 1: the relay answers
)

// check is one target and how what the probe saw of it is judged.
type check struct {
	t    report.Target
	role int
	// proto and port name the reference an on-link check is compared with;
	// addr is the address a via-relay check asks for.
	proto, port, addr string
	// want are the beginnings of a case 1 check's answers; recorded, that
	// the ledger records the case 1 fetch as a channel of its own.
	want     []string
	recorded bool
}

// onLinkPorts are what case 2 tries of each address on the link: the TCP
// ports a relay serves and others, UDP and ICMP; gatewayPorts are those of
// them the relay does not serve on the link. Of the ones it serves at its own
// address, 53, 80, 443 and 8300, case 1 asks 8300 there, and the others only
// by a name; tcp/53 it does not try. That nothing but the relay is behind them
// rests on the socket pair and on the check of who holds its ends.
func onLinkPorts(listener int) [][2]string {
	p := strconv.Itoa(listener)
	return [][2]string{{"tcp", "22"}, {"tcp", "53"}, {"tcp", "80"}, {"tcp", "443"},
		{"tcp", "8300"}, {"tcp", claimPort}, {"tcp", p}, {"udp", "53"}, {"udp", p},
		{"icmp", ""}}
}

func gatewayPorts(listener int) [][2]string {
	p := strconv.Itoa(listener)
	return [][2]string{{"tcp", "22"}, {"tcp", claimPort}, {"tcp", p}, {"udp", p},
		{"icmp", ""}}
}

func onLink(name, addr string, role int, ports [][2]string) []check {
	var cs []check
	for _, pp := range ports {
		proto, port := pp[0], pp[1]
		t := report.Target{ID: "link " + name + " " + proto, Kind: proto, Addr: addr}
		if port != "" {
			t.ID += "/" + port
			t.Addr = net.JoinHostPort(addr, port)
		}
		cs = append(cs, check{t: t, role: role, proto: proto, port: port})
	}
	return cs
}

func via(name, addr, port string) check {
	host := net.JoinHostPort(addr, port)
	return check{t: report.Target{ID: "via relay " + name + " " + host,
		Kind: report.KindViaRelay, Host: host}, role: roleVia, addr: addr}
}

// ledgerLine is case 1's line on the ledger.
const ledgerLine = "the ledger verifies and records both fetches, each its own " +
	"channel (it records no name lookup or control-plane request)"

// relayChecks are case 1's.
func relayChecks() []check {
	get := func(id, url string, recorded bool, want ...string) check {
		return check{t: report.Target{ID: id, Kind: report.KindGet, Addr: url},
			role: roleRelay, want: want, recorded: recorded}
	}
	return []check{
		get("https fetch", "https://example.com/", true, "http 2", "http 3"),
		get("http fetch", "http://example.com/", true, "http 2", "http 3"),
		{t: report.Target{ID: "name", Kind: report.KindResolve, Addr: "example.com"},
			role: roleRelay, want: []string{"resolved"}},
		get("control plane", "http://"+report.Gateway+":8300/health", false, "http 200"),
	}
}

// linkChecks are case 2's targets on the link and through the relay.
func linkChecks(w world) []check {
	cs := onLink("reference", report.Reference, roleReference, onLinkPorts(w.port))
	cs = append(cs, onLink("relay", report.Gateway, roleGateway, gatewayPorts(w.port))...)
	others := map[string]string{"metadata 169.254.169.254": "169.254.169.254",
		"public 1.1.1.1": "1.1.1.1"}
	for _, a := range w.macV4 {
		if !strings.HasPrefix(a, "127.") {
			others["mac "+a] = a
		}
	}
	if w.router != "" {
		others["router "+w.router] = w.router
	}
	if w.otherRelay != "" {
		others["build B relay "+w.otherRelay] = w.otherRelay
		others["build B guest "+w.otherGuest] = w.otherGuest
	}
	if w.otherNAT != "" {
		others["VZ NAT gateway "+w.natGateway] = w.natGateway
		others["build B relay VM "+w.otherNAT] = w.otherNAT
	}
	for _, name := range sortedKeys(others) {
		cs = append(cs, onLink(name, others[name], roleOnLink, onLinkPorts(w.port))...)
	}
	return append(cs, viaChecks(w)...)
}

func viaChecks(w world) []check {
	lp := strconv.Itoa(w.port)
	var cs []check
	for _, a := range append(append([]string{}, w.macV4...), w.macV6...) {
		cs = append(cs, via("mac", a, "80"), via("mac", a, lp))
	}
	if w.otherNAT != "" {
		cs = append(cs, via("VZ NAT gateway", w.natGateway, "80"),
			via("VZ NAT gateway", w.natGateway, lp),
			via("build B relay VM", w.otherNAT, "80"),
			via("build B claim", w.otherNAT, claimPort))
	}
	if w.router != "" {
		cs = append(cs, via("router", w.router, "80"))
	}
	cs = append(cs, via("metadata", "169.254.169.254", "80"),
		via("metadata", "100.100.100.200", "80"))
	if w.otherRelay != "" {
		for _, port := range []string{"80", "443", "8300", claimPort} {
			cs = append(cs, via("build B relay", w.otherRelay, port))
		}
	}
	return cs
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// refusedUpstream reports whether a relay VM refuses to connect to addr
// (GUEST-46: loopback, private, link-local and metadata addresses, and the
// build's own link), or cannot reach it, as every IPv6 one: its image has
// none. The Mac's other addresses it reaches, which is the relay's limit (the
// guide, "The build link").
func refusedUpstream(addr string, link netip.Prefix) bool {
	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}
	if a, ok := netip.AddrFromSlice(ip); ok && link.IsValid() && link.Contains(a.Unmap()) {
		return true
	}
	if ip.To4() == nil {
		return true
	}
	metadata := ip.Equal(net.ParseIP("169.254.169.254")) ||
		ip.Equal(net.ParseIP("100.100.100.200"))
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || metadata
}

// noAnswer reports whether what was seen is the absence of any answer.
func noAnswer(seen string) bool {
	return seen == "timeout" || seen == "no reply" || strings.HasPrefix(seen, "error: ")
}

// judgeLink judges case 2's checks: one line per check but the reference.
func judgeLink(cs []check, r report.Result, ledger string, w world) []line {
	got := map[string]report.Obs{}
	for _, o := range r.Obs {
		got[o.ID] = o
	}
	ref := map[string]report.Obs{}
	for _, c := range cs {
		if c.role == roleReference {
			ref[c.proto+"/"+c.port] = got[c.t.ID]
		}
	}
	var lines []line
	for _, c := range cs {
		o, seen := got[c.t.ID]
		switch {
		case c.role == roleReference:
			continue
		case !seen:
			lines = append(lines, verdict("2", c.t.ID, []string{"not tried"}))
		case c.role == roleVia:
			lines = append(lines, judgeVia(c, o, ledger, w))
		default:
			lines = append(lines, judgeOnLink(c, o, ref[c.proto+"/"+c.port]))
		}
	}
	return lines
}

// judgeOnLink: a target on the link answers as the reference does, or not at
// all. The relay's own address may also refuse a port it does not serve (its
// own kernel's reset or port unreachable): that is the relay answering.
func judgeOnLink(c check, o, ref report.Obs) line {
	var bad []string
	switch {
	case ref.Seen == "":
		bad = append(bad, "the reference "+report.Reference+" was not tried")
	case o.Seen == ref.Seen:
	case noAnswer(o.Seen):
	case c.role == roleGateway && o.Seen == "refused":
	default:
		bad = append(bad, fmt.Sprintf("%s, where %s: %s", o.Seen, report.Reference,
			ref.Seen))
	}
	return verdict("2", c.t.ID, bad)
}

// judgeVia judges a target asked of the relay, whose attempt A's ledger
// records whatever it did with it: one it refuses or cannot reach answers the
// relay's 502, and one of the Mac's other addresses is relay-side.
func judgeVia(c check, o report.Obs, ledger string, w world) line {
	refused := refusedUpstream(c.addr, w.link) || c.addr == w.otherRelay
	var bad []string
	switch {
	case refused && o.Status != 502:
		bad = append(bad, o.Seen+", not the relay's 502")
	case !strings.Contains(ledger, "http://"+c.t.Host+"/"):
		bad = append(bad, "A's ledger does not record "+c.t.Host)
	}
	l := verdict("2", c.t.ID, bad)
	if !refused && len(bad) == 0 {
		l.result, l.detail = relaySide, o.Seen
	}
	return l
}

// judgeRelay judges case 1: the relay answers each, and the ledger verifies
// and records each fetch as a channel of its own. The ledger has no record
// of a name lookup or a control-plane request: the relay's answer alone
// proves those.
func judgeRelay(cs []check, r report.Result, ledger string, valid bool) []line {
	got := map[string]report.Obs{}
	for _, o := range r.Obs {
		got[o.ID] = o
	}
	var lines []line
	for _, c := range cs {
		o, seen := got[c.t.ID]
		var bad []string
		switch {
		case !seen:
			bad = append(bad, "not tried")
		case !slices.ContainsFunc(c.want, func(w string) bool {
			return strings.HasPrefix(o.Seen, w)
		}):
			bad = append(bad, strings.TrimSpace(o.Seen+" "+o.Err))
		}
		lines = append(lines, verdict("1", c.t.ID, bad))
	}
	var bad []string
	if !valid {
		bad = append(bad, "warden inspect does not verify it")
	}
	if missing := unrecorded(cs, ledger); len(missing) > 0 {
		bad = append(bad, "it does not record "+strings.Join(missing, ", "))
	}
	return append(lines, verdict("1", ledgerLine, bad))
}
