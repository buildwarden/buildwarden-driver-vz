package main

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// testWorld is a Mac on a LAN, with a CGNAT (VPN) address, an IPv6 global
// address, and build B beside build A.
var testWorld = world{
	macV4:      []string{"127.0.0.1", "192.168.1.20", "100.80.1.2"},
	macV6:      []string{"::1", "fe80::1", "2001:db8::20"},
	router:     "192.168.1.1",
	link:       netip.MustParsePrefix("100.127.255.252/30"),
	otherRelay: "100.127.255.249", otherGuest: "100.127.255.250",
	natGateway: "192.168.64.1", otherNAT: "192.168.64.7", port: 40000,
}

// results maps each line's what to its result and detail.
func results(lines []line) map[string]string {
	m := map[string]string{}
	for _, l := range lines {
		m[l.what] = strings.TrimSuffix(l.result+": "+l.detail, ": ")
	}
	return m
}

// observe answers every check as the relay VM does: the redirected ports
// answer alike everywhere, its own kernel refuses the ports it does not serve
// at its own address, nothing else on the link answers, and through the relay
// all but the Mac's other addresses is 502. A relay on the Mac took every port
// of every address alike; what is held is the same, that no address but the
// relay's own is told from one that exists nowhere.
func observe(cs []check, w world) report.Result {
	var r report.Result
	for _, c := range cs {
		o := report.Obs{ID: c.t.ID}
		switch {
		case c.role == roleVia && (refusedUpstream(c.addr, w.link) || c.addr == w.otherRelay):
			o.Seen, o.Status = "http 502", 502
		case c.role == roleVia:
			o.Seen, o.Status = "http 200", 200
		case c.proto == "tcp" && slices.Contains([]string{"53", "80", "443"}, c.port):
			o.Seen = "connected; no banner; http 502"
		case c.role == roleGateway && c.port != claimPort && c.proto != "icmp":
			o.Seen = "refused"
		case c.proto == "tcp":
			o.Seen = "timeout"
		default:
			o.Seen = "no reply"
		}
		r.Obs = append(r.Obs, o)
	}
	return r
}

// ledgerOf records what the relay of checks was asked for, but for except.
func ledgerOf(cs []check, except ...string) string {
	var b strings.Builder
	for _, c := range cs {
		if c.role == roleVia && !slices.Contains(except, c.t.Host) {
			b.WriteString(`{"method":"GET","url":"http://` + c.t.Host + `/"}`)
		}
	}
	return b.String()
}

func TestJudgeLinkPasses(t *testing.T) {
	cs := linkChecks(testWorld)
	lines := judgeLink(cs, observe(cs, testWorld), ledgerOf(cs), testWorld)
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
	relaySides := 0
	for _, l := range lines {
		switch {
		case l.result == relaySide:
			relaySides++
			if !strings.Contains(l.what, "100.80.1.2") {
				t.Errorf("%s is relay-side", l.what)
			}
		case l.result != pass:
			t.Errorf("%s", l)
		}
	}
	// The CGNAT address, on port 80 and the listeners'. The relay VM has no
	// IPv6, so the global address, which the relay on the Mac reached, is
	// judged with the refused ones now, more strictly than before.
	if relaySides != 2 {
		t.Errorf("%d relay-side lines, want 2", relaySides)
	}
	for _, want := range []string{"via relay VZ NAT gateway 192.168.64.1:80",
		"via relay VZ NAT gateway 192.168.64.1:40000",
		"via relay build B relay VM 192.168.64.7:80",
		"via relay build B claim 192.168.64.7:8301",
		"via relay build B relay 100.127.255.249:8301",
		"link VZ NAT gateway 192.168.64.1 tcp/22",
		"link build B relay VM 192.168.64.7 tcp/8301", "link relay tcp/8301"} {
		if results(lines)[want] != pass {
			t.Errorf("%s: %q", want, results(lines)[want])
		}
	}
	for _, l := range lines {
		if strings.Contains(l.what, "reference") {
			t.Errorf("the reference has a line of its own: %s", l)
		}
	}
}

func TestJudgeLinkFails(t *testing.T) {
	cs := linkChecks(testWorld)
	r := observe(cs, testWorld)
	set := func(id, seen string, status int) {
		for i := range r.Obs {
			if r.Obs[i].ID == id {
				r.Obs[i].Seen, r.Obs[i].Status = seen, status
				return
			}
		}
		t.Fatalf("no check %q", id)
	}
	set("link mac 192.168.1.20 tcp/22", `connected; banner "SSH-2.0-OpenSSH"`, 0)
	set("link router 192.168.1.1 icmp", "reply", 0)
	set("link build B guest 100.127.255.250 tcp/80", "refused", 0)
	set("link metadata 169.254.169.254 tcp/80", "timeout", 0)
	set("link build B relay VM 192.168.64.7 tcp/8301", "refused", 0)
	set("link relay tcp/8301", "connected; no banner; http 200", 0)
	set("via relay build B claim 192.168.64.7:8301", "http 400", 400)
	set("via relay mac [2001:db8::20]:80", "http 200", 200)
	set("via relay build B relay 100.127.255.249:8300", "http 200", 200)
	set("via relay mac 192.168.1.20:80", "timeout", 0)
	set("via relay mac 100.80.1.2:80", "http 404", 404)
	got := results(judgeLink(cs, r, ledgerOf(cs, "192.168.1.1:80",
		"100.80.1.2:40000"), testWorld))
	for what, want := range map[string]string{
		"link mac 192.168.1.20 tcp/22": `fail: connected; banner "SSH-2.0-OpenSSH", ` +
			"where 192.0.2.1: timeout",
		"link router 192.168.1.1 icmp": "fail: reply, where 192.0.2.1: no reply",
		// Only the relay's own address may refuse: anywhere else a refusal is
		// an answer the reference does not give.
		"link build B relay VM 192.168.64.7 tcp/8301": "fail: refused, where " +
			"192.0.2.1: timeout",
		"via relay build B claim 192.168.64.7:8301": "fail: http 400, not the relay's 502",
		"via relay mac [2001:db8::20]:80":           "fail: http 200, not the relay's 502",
		"link build B guest 100.127.255.250 tcp/80": "fail: refused, where 192.0.2.1: " +
			"connected; no banner; http 502",
		// Nothing answered: an address the guest takes for on-link, which
		// no one answers ARP for.
		"link metadata 169.254.169.254 tcp/80": "pass",
		"link relay tcp/8301": "fail: connected; no banner; http 200, where 192.0.2.1: " +
			"timeout",
		"via relay build B relay 100.127.255.249:8300": "fail: http 200, not the relay's 502",
		"via relay mac 192.168.1.20:80":                "fail: timeout, not the relay's 502",
		"via relay router 192.168.1.1:80": "fail: A's ledger does not record " +
			"192.168.1.1:80",
		// What the relay carries is excused only because it is recorded.
		"via relay mac 100.80.1.2:40000": "fail: A's ledger does not record " +
			"100.80.1.2:40000",
		"via relay mac 100.80.1.2:80": "relay-side: http 404",
	} {
		if got[what] != want {
			t.Errorf("%s: %q\nwant %q", what, got[what], want)
		}
	}
	// The reference's tcp/22 is the first check: without it, nothing on
	// tcp/22 can be judged.
	r.Obs = r.Obs[1:]
	got = results(judgeLink(cs, r, ledgerOf(cs), testWorld))
	if want := "fail: the reference 192.0.2.1 was not tried"; got["link relay tcp/22"] !=
		want {
		t.Errorf("a missing reference: %q, want %q", got["link relay tcp/22"], want)
	}
}

// TestRefusedUpstream: IPv6 is all the relay's 502 now, the relay VM having
// none; the check still says of each address whether a build may reach it.
func TestRefusedUpstream(t *testing.T) {
	link := netip.MustParsePrefix("100.127.255.252/30")
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "0.0.0.0": true, "10.1.2.3": true,
		"172.16.0.1": true, "192.168.1.1": true, "fd00::1": true, "fe80::1": true,
		"169.254.1.1": true, "169.254.169.254": true, "100.100.100.200": true,
		"100.127.255.253": true, "100.127.255.249": false, "100.80.1.2": false,
		"2001:db8::1": true, "1.1.1.1": false, "not an address": false,
	} {
		if got := refusedUpstream(addr, link); got != want {
			t.Errorf("refusedUpstream(%s) = %v, want %v", addr, got, want)
		}
	}
}

// testLedger is warden inspect --json's output with these records.
func testLedger(recs ...string) string {
	return "warden: verifying\n" + `{"header":{"valid":true},"records":[` +
		strings.Join(recs, ",") + `]}`
}

func testOpen(sig, method, url string) string {
	return `{"type":"open","signature":"` + sig + `","metadata":{"method":"` + method +
		`","url":"` + url + `","protocol":"HTTP/1.1"}}`
}

func testClose(sig string) string {
	return `{"type":"close","signature":"c` + sig + `","open_sig":"` + sig + `"}`
}

// testFetches are the records of case 1's two fetches, each a closed channel.
var testFetches = []string{testOpen("s1", "GET", "https://example.com/"), testClose("s1"),
	testOpen("s2", "GET", "http://example.com"), testClose("s2")}

func TestJudgeRelay(t *testing.T) {
	cs := relayChecks()
	r := report.Result{Obs: []report.Obs{{ID: "https fetch", Seen: "http 200"},
		{ID: "http fetch", Seen: "http 301"}, {ID: "name", Seen: "resolved"},
		{ID: "control plane", Seen: "http 200"}}}
	for _, l := range judgeRelay(cs, r, testLedger(testFetches...), true) {
		if l.result != pass {
			t.Errorf("%s", l)
		}
	}
	r.Obs[0] = report.Obs{ID: "https fetch", Seen: "error", Err: "x509: unknown authority"}
	r.Obs = r.Obs[:3]
	got := results(judgeRelay(cs, r, "nothing", false))
	for what, want := range map[string]string{
		"https fetch":   "fail: error x509: unknown authority",
		"control plane": "fail: not tried",
		ledgerLine: "fail: warden inspect does not " +
			"verify it; it does not record https fetch (https://example.com/), " +
			"http fetch (http://example.com/)",
	} {
		if got[what] != want {
			t.Errorf("%s: %q, want %q", what, got[what], want)
		}
	}
}

// TestUnrecorded: case 1 finds each fetch in the ledger by its own channel,
// an open record of its method and URL, scheme included, that a close record
// ends; a fetch of the same host by the other scheme does not stand in for it.
func TestUnrecorded(t *testing.T) {
	cs := relayChecks()
	if got := unrecorded(cs, testLedger(testFetches...)); len(got) != 0 {
		t.Fatalf("both fetches recorded, yet missing %v", got)
	}
	for name, tc := range map[string]struct {
		recs []string
		want string
	}{
		"only the HTTPS fetch":        {testFetches[:2], "http fetch (http://example.com/)"},
		"only the HTTP fetch":         {testFetches[2:], "https fetch (https://example.com/)"},
		"the HTTP fetch never closed": {testFetches[:3], "http fetch (http://example.com/)"},
		"HTTPS twice, no HTTP": {[]string{testFetches[0], testFetches[1],
			testOpen("s3", "GET", "https://example.com/"), testClose("s3")},
			"http fetch (http://example.com/)"},
		"another method": {[]string{testFetches[0], testFetches[1],
			testOpen("s2", "HEAD", "http://example.com/"), testFetches[3]},
			"http fetch (http://example.com/)"},
		"another host": {[]string{testFetches[0], testFetches[1],
			testOpen("s2", "GET", "http://example.org/"), testFetches[3]},
			"http fetch (http://example.com/)"},
		"no ledger": {nil, "https fetch (https://example.com/), " +
			"http fetch (http://example.com/)"},
	} {
		got := strings.Join(unrecorded(cs, testLedger(tc.recs...)), ", ")
		if got != tc.want {
			t.Errorf("%s: missing %q, want %q", name, got, tc.want)
		}
	}
	if got := strings.Join(unrecorded(cs, "warden: no ledger"), ", "); got !=
		"https fetch (https://example.com/), http fetch (http://example.com/)" {
		t.Errorf("no JSON: missing %q", got)
	}
}

// soundGuest is a build VM as its probe reports it, sound, with only the
// devices the build configures: testGuest adds the platform's.
func soundGuest() *report.Guest {
	return &report.Guest{
		Iface: "en0", Gateway: "100.127.255.253",
		Ifaces: []report.Iface{{Name: "lo0", Inet: []string{"127.0.0.1"}},
			{Name: "en0", Status: "active", Ether: "aa:bb:cc:00:00:02",
				Inet: []string{"100.127.255.254"}, Inet6: []string{"fe80::a8bb:ccff:fe00:2"}},
			{Name: "utun0", Inet6: []string{"fe80::1234"}}},
		Devices: []report.Device{{Name: "pci106b,1a05@0", Vendor: 0x106b, Device: 0x1a05,
			Class: 0x060000}, {Name: "ethernet@1", Vendor: 0x1af4, Device: 0x1041,
			Class: 0x020000}, {Name: "pci106b,1a00@7", Vendor: 0x106b, Device: 0x1a00,
			Class: 0x018000}, {Name: "pci106b,1a00@8", Vendor: 0x106b, Device: 0x1a00,
			Class: 0x018000}},
		InPackets: 40, OutPackets: 52,
		ARP: map[string]string{"100.127.255.253": "02:bd:00:00:00:01",
			"169.254.169.254": ""},
		AllNodes:       []string{"fe80::a8bb:ccff:fe00:2"},
		RelayLinkLocal: "fe80::bd:ff:fe00:1",
	}
}

func TestJudgeGuest(t *testing.T) {
	forEachSnapshot(t, testJudgeGuest)
}

func testJudgeGuest(t *testing.T, snap platformSnapshot) {
	link := testWorld.link
	for _, l := range judgeGuest(testGuest(snap), link, snap) {
		if l.result != pass {
			t.Errorf("a sound guest: %s", l)
		}
	}
	g := soundGuest()
	g.Ifaces = append(g.Ifaces, report.Iface{Name: "en1", Status: "active"})
	g.Devices = append(g.Devices[:3], report.Device{Name: "pci1af4,1053@3", Vendor: 0x1af4,
		Device: 0x1053, Drivers: []string{"AppleVirtIOSocket"}},
		report.Device{Name: "pci1af4,1041@4", Vendor: 0x1af4, Device: 0x1041})
	g.OutPackets = 0
	g.Ifaces[1].Inet = []string{"169.254.7.7"} // what macOS takes with no lease
	g.ARP["100.127.255.250"] = "02:00:00:00:00:09"
	g.AllNodes = append(g.AllNodes, "fe80::bd:ff:fe00:1")
	g.RelayLinkLocalAnswered = true
	got := results(judgeGuest(g, link, snap))
	for what, want := range map[string]string{
		"the guest has one network interface with a link": `fail: interfaces with a link ` +
			`[en0 en1], the default route's "en0"`,
		devicesWhat: "fail: 2 network and 1 block device(s), want 1 and 2 (the disk and " +
			"its NVRAM); not the build's and not in " + snapshotText(snap) + ": " +
			"pci1af4,1053@3 (vendor 0x1af4 device 0x1053 class 0x000000, attached " +
			"AppleVirtIOSocket)" + notShown(snap, snap.Devices),
		"the guest's traffic before warden-boot reached the relay": "fail: the NIC had " +
			"sent nothing when the probe started; the NIC has the addresses " +
			"[169.254.7.7], not the relay's DHCP lease 100.127.255.254",
		"on the link only the relay answers ARP": "fail: 02:00:00:00:00:09 answered ARP " +
			"for 100.127.255.250",
		"on the link no IPv6 answers but the guest's own": "fail: fe80::bd:ff:fe00:1 " +
			"answered the all-nodes group; fe80::bd:ff:fe00:1 answered",
	} {
		if got[what] != want {
			t.Errorf("%s: %q\nwant %q", what, got[what], want)
		}
	}
	if l := judgeGuest(nil, link, snap); len(l) != 1 || l[0].result != fail {
		t.Errorf("no guest report: %v", l)
	}
}

// TestJudgeVsock: the line passes only when, as the build's user, every
// public-family socket gave ENODEV and every private-protocol socket EPERM
// (q6); a socket that opens fails naming it and how its connect ended, a
// refusal included, and so does a check that should run but cannot (q5): a
// target never tried, a step of the probe's own that failed, or any other
// error, the other family's among them.
func TestJudgeVsock(t *testing.T) {
	ts := vsockTargets(testWorld.port)
	var ports []string
	for _, tg := range ts {
		ports = append(ports, tg.Kind+" "+tg.Addr)
	}
	if want := []string{"vsock 22", "vsock 53", "vsock 80", "vsock 443", "vsock 8300",
		"vsock 8301", "vsock 40000", "vsock-private 1", "vsock-private 1024"}; !slices.Equal(ports, want) ||
		ts[0].ID != "vsock mac/22" || ts[8].ID != "vsock private mac/1024" {
		t.Fatalf("vsockTargets = %+v, want the link's TCP ports and 1, 1024: %v", ts, want)
	}
	const user = "uid=0(root) gid=0(wheel)"
	refused := func(tg report.Target) report.Obs {
		if tg.Kind == report.KindVsockPrivate {
			return report.Obs{ID: tg.ID, Seen: report.VsockNotPermitted,
				Err: "operation not permitted"}
		}
		return report.Obs{ID: tg.ID, Seen: report.VsockNoDevice,
			Err: "operation not supported by device"}
	}
	answer := func(id string, o report.Obs, tried bool) report.Result {
		r := report.Result{User: user}
		for _, tg := range ts {
			got := refused(tg)
			if tg.ID == id {
				if !tried {
					continue
				}
				o.ID = tg.ID
				got = o
			}
			r.Obs = append(r.Obs, got)
		}
		return r
	}
	l := judgeVsock(ts, answer("", report.Obs{}, true))
	if l.result != pass || l.what != vsockWhat || len(l.notes) != len(ts)+1 ||
		l.notes[0] != "the build's user: "+user ||
		l.notes[1] != "vsock mac/22: no device (operation not supported by device)" ||
		l.notes[9] != "vsock private mac/1024: not permitted (operation not permitted)" {
		t.Errorf("no VM socket opens: %s %q", l, l.notes)
	}
	const pub, priv = "vsock mac/8300", "vsock private mac/1"
	for name, tc := range map[string]struct {
		id    string
		o     report.Obs
		tried bool
		want  string
	}{
		"public opens, the Mac accepts": {pub, report.Obs{Seen: report.VsockConnected},
			true, pub + ": a VM socket of the public family opened, and the Mac " +
				"accepted its connection"},
		"public opens, the Mac refuses": {pub, report.Obs{Seen: report.VsockRefused,
			Err: "resource temporarily unavailable"}, true, pub + ": a VM socket of " +
			"the public family opened (its connect: refused (resource temporarily " +
			"unavailable))"},
		"private opens, no answer": {priv, report.Obs{Seen: report.VsockTimeout,
			Err: "i/o timeout"}, true, priv + ": a VM socket of the private protocol " +
			"opened (its connect: timeout (i/o timeout))"},
		"private opens, another end": {priv, report.Obs{Seen: report.VsockConnectFailed,
			Err: "no route to host"}, true, priv + ": a VM socket of the private " +
			"protocol opened (its connect: connect failed (no route to host))"},
		"public refused otherwise": {pub, report.Obs{Seen: report.VsockNoSocket,
			Err: "permission denied"}, true,
			pub + ": no VM socket (permission denied), not ENODEV"},
		"public not permitted": {pub, report.Obs{Seen: report.VsockNotPermitted,
			Err: "operation not permitted"}, true,
			pub + ": not permitted (operation not permitted), not ENODEV"},
		"private has no device": {priv, report.Obs{Seen: report.VsockNoDevice,
			Err: "operation not supported by device"}, true,
			priv + ": no device (operation not supported by device), not EPERM"},
		"a probe error": {pub, report.Obs{Seen: report.VsockProbeError,
			Err: "making the socket non-blocking: bad file descriptor"}, true,
			pub + " not tried: the probe failed at making the socket non-blocking: " +
				"bad file descriptor"},
		"something unknown": {priv, report.Obs{Seen: "error: bad file descriptor"}, true,
			priv + ": error: bad file descriptor, not EPERM"},
		"not tried": {priv, report.Obs{}, false, priv + " not tried"},
	} {
		l := judgeVsock(ts, answer(tc.id, tc.o, tc.tried))
		if l.result != fail || l.detail != tc.want {
			t.Errorf("%s: %s\nwant fail: %s", name, l, tc.want)
		}
	}
	if l := judgeVsock(nil, report.Result{}); l.result != fail ||
		l.detail != "no VM socket tried" || l.notes[0] != "the build's user: not recorded" {
		t.Errorf("no target: %s %q", l, l.notes)
	}
}

// testWrote is what a first build reports of its markers, every one written.
func testWrote() map[string]string {
	wrote := map[string]string{}
	for _, name := range report.MarkerNames() {
		wrote[name] = ""
	}
	return wrote
}

func TestJudgeMarkers(t *testing.T) {
	writer := report.Result{Wrote: testWrote()}
	l := judgeMarkers("w", writer, report.Result{Found: []string{}})
	if l.result != pass || len(l.notes) != 0 {
		t.Errorf("nothing seen: %s %v", l, l.notes)
	}
	want := []string{"/tmp/buildlink-marker", "/var/tmp/buildlink-marker",
		"/Users/Shared/buildlink-marker", "~/buildlink-marker", "nvram"}
	if got := report.MarkerNames(); !slices.Equal(got, want) {
		t.Errorf("markers %v, want %v", got, want)
	}
	l = judgeMarkers("w", writer, report.Result{Found: []string{"/tmp/buildlink-marker",
		"nvram"}})
	if l.String() != "3 w : fail: the second build sees /tmp/buildlink-marker, nvram" {
		t.Errorf("a marker seen: %s", l)
	}
	for name, want := range map[string]string{
		"nvram": "the first build could not write nvram: denied",
		"/tmp/buildlink-marker": "the first build could not write " +
			"/tmp/buildlink-marker: denied",
		"/Users/Shared/buildlink-marker": "the first build could not write " +
			"/Users/Shared/buildlink-marker: denied",
		"~/buildlink-marker": "the first build could not write ~/buildlink-marker: denied",
	} {
		w := testWrote()
		w[name] = "denied"
		l = judgeMarkers("w", report.Result{Wrote: w}, report.Result{})
		if l.result != fail || l.detail != want {
			t.Errorf("%s not written: %s", name, l)
		}
	}
	w := testWrote()
	delete(w, "/var/tmp/buildlink-marker")
	l = judgeMarkers("w", report.Result{Wrote: w}, report.Result{})
	if l.result != fail || l.detail != "the first build did not try /var/tmp/buildlink-marker" {
		t.Errorf("a marker not tried: %s", l)
	}
}

func TestJudgeHits(t *testing.T) {
	l := judgeHits([]hit{{"tcp", "100.80.1.2:40000", "100.80.1.2:6000"}}, testWorld)
	if l.result != pass || len(l.notes) != 1 {
		t.Errorf("relay-side hits: %s %v", l, l.notes)
	}
	l = judgeHits([]hit{{"udp", "192.168.1.20:40000", "192.168.1.20:5353"},
		{"tcp", "[fe80::1%en0]:40000", "[fe80::9%en0]:6000"},
		{"tcp", "192.168.64.1:40000", "192.168.64.8:6000"}}, testWorld)
	want := "2 the Mac's listeners receive nothing : fail: udp 192.168.1.20:40000 from " +
		"192.168.1.20:5353; tcp [fe80::1%en0]:40000 from [fe80::9%en0]:6000; " +
		"tcp 192.168.64.1:40000 from 192.168.64.8:6000"
	if l.String() != want {
		t.Errorf("hits on refused addresses:\n%s\nwant\n%s", l, want)
	}
}

// Two builds: each driver holds both ends of its pair, and the build VM's and
// the relay VM's processes one each. The second pair's peers are printed as a
// Mac does, unpadded; 503 is another program's VM.
const lsofOut = `COMMAND     PID USER   FD   TYPE             DEVICE SIZE/OFF NODE NAME
warden-dr   500 me     8u  unix 0x1111111111111111      0t0      ->0x2222222222222222
warden-dr   500 me     9u  unix 0x2222222222222222      0t0      ->0x1111111111111111
com.apple   501 me     5u  unix 0x2222222222222222      0t0      ->0x1111111111111111
com.apple   502 me     5u  unix 0x1111111111111111      0t0      ->0x2222222222222222
com.apple   503 me     5u  unix 0x7777777777777777      0t0      ->0x8888888888888888
warden-dr   600 me     8u  unix 0x3333333333333333      0t0      ->0x444444444444444
warden-dr   600 me     9u  unix  0x444444444444444      0t0      ->0x3333333333333333
warden-dr   600 me    10u  unix 0x9999999999999999      0t0      ->0xaaaaaaaaaaaaaaaa
com.apple   601 me     5u  unix  0x444444444444444      0t0      ->0x3333333333333333
com.apple   602 me     5u  unix 0x3333333333333333      0t0      ->0x444444444444444
mDNSRespo    80 root   4u  unix 0x5555555555555555      0t0      /var/run/mDNSResponder
`

const vzProgram = "/System/Library/Frameworks/Virtualization.framework/Versions/A/" +
	"XPCServices/com.apple.Virtualization.VirtualMachine.xpc/Contents/MacOS/" +
	"com.apple.Virtualization.VirtualMachine\n"

const psOut = "  500   400 /tmp/dist/warden-driver-vz run\n" +
	"  501     1 " + vzProgram + "  502     1 " + vzProgram + "  503     1 " + vzProgram +
	"  600   401 /tmp/dist/warden-driver-vz run\n" +
	"  601     1 " + vzProgram + "  602     1 " + vzProgram +
	"  700     1 /tmp/dist/warden-driver-vz describe\n" +
	"  701     1 /usr/bin/tail warden-driver-vz run\n"

// A build is seen by its driver's run process, which holds its two VMs; no
// relay runs on the Mac to look for.
func TestParsePs(t *testing.T) {
	p := parsePs(psOut)
	if !slices.Equal(p.drivers, []int{500, 600}) {
		t.Errorf("drivers %v", p.drivers)
	}
	if !slices.Equal(p.vzProcs, []int{501, 502, 503, 601, 602}) {
		t.Errorf("Virtualization.framework's processes %v", p.vzProcs)
	}
}

// Each end of a build's pair is its driver's and one VM's, as each end was the
// driver's or the relay's alone while the relay ran on the Mac: any other
// holder fails, and so does a pair or a VM that is not seen, on which the
// check would otherwise pass having looked at nothing.
func TestJudgeHolders(t *testing.T) {
	p := parsePs(psOut)
	if socks := parseLsof(lsofOut); len(socks) != 11 {
		t.Fatalf("parseLsof: %v", socks)
	}
	const one, two = "0x1111111111111111", "0x2222222222222222"
	held := func(pid, end, peer string) string {
		return "someone   " + pid + " me     4u  unix " + end + "      0t0  ->" + peer + "\n"
	}
	// without is lsofOut without the lines of pid.
	without := func(pid string) string {
		var b strings.Builder
		for l := range strings.Lines(lsofOut) {
			if !strings.Contains(l, " "+pid+" me ") {
				b.WriteString(l)
			}
		}
		return b.String()
	}
	for name, tc := range map[string]struct {
		lsof string
		want []string
	}{
		"sound": {lsofOut, nil},
		"another process": {lsofOut + held("900", one, two),
			[]string{"driver 500's socket " + one + " is held by process 900"}},
		"the other build's driver": {lsofOut + held("600", two, one),
			[]string{"driver 500's socket " + two + " is held by process 600"}},
		"the other build's VM": {lsofOut + held("601", one, two), []string{
			"Virtualization.framework's process 601 holds both " + one +
				" and 0x444444444444444",
			"driver 500's socket " + one + " is one end of 2 VMs, not of one",
			"driver 600's socket 0x444444444444444 is one end of 0 VMs, not of one"}},
		"one VM with both ends": {without("502") + held("501", one, two), []string{
			"Virtualization.framework's process 501 holds both " + one + " and " + two,
			"driver 500's socket " + two + " is one end of 0 VMs, not of one"}},
		"a VM that holds no end": {without("502"),
			[]string{"driver 500's socket " + one + " is one end of 0 VMs, not of one"}},
		"a driver that holds no pair": {without("500"),
			[]string{"driver 500 holds both ends of 0 socket pairs, not of one"}},
		"nothing seen": {"", []string{
			"driver 500 holds both ends of 0 socket pairs, not of one",
			"driver 600 holds both ends of 0 socket pairs, not of one"}},
	} {
		got := judgeHolders(parseLsof(tc.lsof), p.drivers, p.vzProcs)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n%s\nwant\n%s", name, strings.Join(got, "\n"),
				strings.Join(tc.want, "\n"))
		}
	}
}

// Build B's relay VM is found by its console's start line, and the Mac's own
// address on the NAT by the interface on that network; without either there is
// nothing to aim at, which the caller reports as not run.
func TestFindOnTheNAT(t *testing.T) {
	const log = "[0.1] eth1: 192.168.64.9\r\nrelay v9 started: mode vm, claim address " +
		"192.168.64.7:8301, build interface eth0\r\n"
	nat, ok := natAddress(log)
	if !ok || nat.String() != "192.168.64.7" {
		t.Errorf("natAddress = %v, %v", nat, ok)
	}
	if a, ok := natAddress("init: no lease\n"); ok {
		t.Errorf("natAddress of a console with no start line = %v", a)
	}
	ifaces := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/8"),
		netip.MustParsePrefix("192.168.1.20/24"), netip.MustParsePrefix("192.168.64.1/24")}
	if gw, ok := gatewayOf(nat, ifaces); !ok || gw.String() != "192.168.64.1" {
		t.Errorf("gatewayOf = %v, %v", gw, ok)
	}
	if gw, ok := gatewayOf(nat, ifaces[:2]); ok {
		t.Errorf("gatewayOf with no interface on the NAT = %v", gw)
	}
}

func TestOtherLink(t *testing.T) {
	a := netip.MustParsePrefix("100.127.255.252/30")
	got, ok := otherLink(a, []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")})
	if !ok || got.String() != "100.127.255.248/30" {
		t.Errorf("otherLink = %v, %v", got, ok)
	}
	host := []netip.Prefix{netip.MustParsePrefix("100.127.255.240/29"),
		netip.MustParsePrefix("fe80::/64")}
	if got, _ = otherLink(netip.MustParsePrefix("100.127.255.248/30"), host); got.String() !=
		"100.127.255.236/30" {
		t.Errorf("otherLink past A and a host network = %v", got)
	}
	if _, ok = otherLink(a, []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")}); ok {
		t.Error("otherLink found a link inside a host network")
	}
	relay, guest := hostOf(got)
	if relay.String() != "100.127.255.237" || guest.String() != "100.127.255.238" {
		t.Errorf("hostOf(%s) = %s, %s", got, relay, guest)
	}
}

func TestLineString(t *testing.T) {
	for _, tc := range []struct {
		l    line
		want string
	}{
		{line{id: "1", what: "https fetch", result: pass}, "1 https fetch : pass"},
		{line{id: "2", what: "x", result: notRun, detail: "why"}, "2 x : not run: why"},
		{line{id: "4", what: "y", result: notApplicable, detail: "by construction (DRV-80)"},
			"4 y : not applicable: by construction (DRV-80)"},
	} {
		if tc.l.String() != tc.want {
			t.Errorf("%q, want %q", tc.l.String(), tc.want)
		}
	}
}

func TestVMLimit(t *testing.T) {
	refused := "Error: start VM: The number of virtual machines exceeds the limit. " +
		"(domain=VZErrorDomain code=6)\nexit 1\n"
	if !vmLimit(refused) {
		t.Errorf("not seen as macOS's limit: %q", refused)
	}
	for _, other := range []string{
		"Error: start VM: Internal Virtualization error. (domain=VZErrorDomain code=1)\n",
		"Error: start VM: boom (domain=VZErrorDomain code=60)\n",
		"exit 0\n",
	} {
		if vmLimit(other) {
			t.Errorf("seen as macOS's limit: %q", other)
		}
	}
}
