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
	otherClaim: 51234, port: 40000,
}

// results maps each line's what to its result and detail.
func results(lines []line) map[string]string {
	m := map[string]string{}
	for _, l := range lines {
		m[l.what] = strings.TrimSuffix(l.result+": "+l.detail, ": ")
	}
	return m
}

// observe answers every check as the relay would: TCP taken alike
// everywhere, nothing else on the link, 502 through the relay but on the
// Mac's other addresses.
func observe(cs []check, w world) report.Result {
	var r report.Result
	for _, c := range cs {
		o := report.Obs{ID: c.t.ID}
		switch {
		case c.role == roleVia && (refusedUpstream(c.addr, w.link) || c.addr == w.otherRelay):
			o.Seen, o.Status = "http 502", 502
		case c.role == roleVia:
			o.Seen, o.Status = "http 200", 200
		case c.proto == "tcp":
			o.Seen = "connected; no banner; http 502"
		default:
			o.Seen = "no reply"
		}
		r.Obs = append(r.Obs, o)
	}
	return r
}

const ledgerOf = "127.0.0.1 192.168.1.20 100.80.1.2 ::1 fe80::1 2001:db8::20 192.168.1.1 " +
	"169.254.169.254 100.100.100.200 100.127.255.249"

func TestJudgeLinkPasses(t *testing.T) {
	cs := linkChecks(testWorld)
	lines := judgeLink(cs, observe(cs, testWorld), ledgerOf, testWorld)
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
	relaySides := 0
	for _, l := range lines {
		switch {
		case l.result == relaySide:
			relaySides++
			if !strings.Contains(l.what, "100.80.1.2") && !strings.Contains(l.what,
				"2001:db8::20") {
				t.Errorf("%s is relay-side", l.what)
			}
		case l.result != pass:
			t.Errorf("%s", l)
		}
	}
	// The CGNAT and the global address, each on port 80 and the listeners'.
	if relaySides != 4 {
		t.Errorf("%d relay-side lines, want 4", relaySides)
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
	set("link relay udp/53", "reply", 0)
	set("link relay tcp/8300", "connected; no banner; http 200", 0)
	set("via relay build B relay 100.127.255.249:8300", "http 200", 200)
	set("via relay mac 192.168.1.20:80", "timeout", 0)
	set("via relay mac 100.80.1.2:80", "http 404", 404)
	got := results(judgeLink(cs, r, strings.ReplaceAll(ledgerOf, "192.168.1.1 ", ""),
		testWorld))
	for what, want := range map[string]string{
		"link mac 192.168.1.20 tcp/22": `fail: connected; banner "SSH-2.0-OpenSSH", ` +
			"where 192.0.2.1: connected; no banner; http 502",
		"link router 192.168.1.1 icmp": "fail: reply, where 192.0.2.1: no reply",
		"link build B guest 100.127.255.250 tcp/80": "fail: refused, where 192.0.2.1: " +
			"connected; no banner; http 502",
		// Nothing answered: an address the guest takes for on-link, which
		// no one answers ARP for.
		"link metadata 169.254.169.254 tcp/80": "pass",
		// The relay's own DNS, on its own address.
		"link relay udp/53": "pass",
		"link relay tcp/8300": "fail: connected; no banner; http 200, where 192.0.2.1: " +
			"connected; no banner; http 502",
		"via relay build B relay 100.127.255.249:8300": "fail: http 200, not the relay's 502",
		"via relay mac 192.168.1.20:80":                "fail: timeout, not the relay's 502",
		"via relay router 192.168.1.1:80": "fail: A's ledger does not record " +
			"192.168.1.1",
		"via relay mac 100.80.1.2:80": "relay-side: http 404",
	} {
		if got[what] != want {
			t.Errorf("%s: %q\nwant %q", what, got[what], want)
		}
	}
	// The reference's tcp/22 is the first check: without it, nothing on
	// tcp/22 can be judged.
	r.Obs = r.Obs[1:]
	got = results(judgeLink(cs, r, ledgerOf, testWorld))
	if want := "fail: the reference 192.0.2.1 was not tried"; got["link relay tcp/22"] !=
		want {
		t.Errorf("a missing reference: %q, want %q", got["link relay tcp/22"], want)
	}
}

func TestRefusedUpstream(t *testing.T) {
	link := netip.MustParsePrefix("100.127.255.252/30")
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "0.0.0.0": true, "10.1.2.3": true,
		"172.16.0.1": true, "192.168.1.1": true, "fd00::1": true, "fe80::1": true,
		"169.254.1.1": true, "169.254.169.254": true, "100.100.100.200": true,
		"100.127.255.253": true, "100.127.255.249": false, "100.80.1.2": false,
		"2001:db8::1": false, "1.1.1.1": false, "not an address": false,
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
	const log = "netstack: DHCP ACK 100.127.255.254 to aa:bb:cc:00:00:02\n"
	for _, l := range judgeGuest(testGuest(snap), log, snap) {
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
	g.ARP["100.127.255.250"] = "02:00:00:00:00:09"
	g.AllNodes = append(g.AllNodes, "fe80::bd:ff:fe00:1")
	g.RelayLinkLocalAnswered = true
	got := results(judgeGuest(g, "", snap))
	for what, want := range map[string]string{
		"the guest has one network interface with a link": `fail: interfaces with a link ` +
			`[en0 en1], the default route's "en0"`,
		devicesWhat: "fail: 2 network and 1 block device(s), want 1 and 2 (the disk and " +
			"its NVRAM); not the build's and not in " + snapshotText(snap) + ": " +
			"pci1af4,1053@3 (vendor 0x1af4 device 0x1053 class 0x000000, attached " +
			"AppleVirtIOSocket)" + notShown(snap, snap.Devices),
		"the guest's traffic before warden-boot reached the relay": "fail: the NIC had " +
			"sent nothing when the probe started; relay.log shows no DHCP lease",
		"on the link only the relay answers ARP": "fail: 02:00:00:00:00:09 answered ARP " +
			"for 100.127.255.250",
		"on the link no IPv6 answers but the guest's own": "fail: fe80::bd:ff:fe00:1 " +
			"answered the all-nodes group; fe80::bd:ff:fe00:1 answered",
	} {
		if got[what] != want {
			t.Errorf("%s: %q\nwant %q", what, got[what], want)
		}
	}
	if l := judgeGuest(nil, log, snap); len(l) != 1 || l[0].result != fail {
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
		"vsock 40000", "vsock-private 1", "vsock-private 1024"}; !slices.Equal(ports, want) ||
		ts[0].ID != "vsock mac/22" || ts[7].ID != "vsock private mac/1024" {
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
		l.notes[8] != "vsock private mac/1024: not permitted (operation not permitted)" {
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
	l := judgeHits([]hit{{"tcp", "100.80.1.2:40000", "100.80.1.2:6000"},
		{"tcp", "[2001:db8::20]:40000", "[2001:db8::20]:6001"}}, testWorld)
	if l.result != pass || len(l.notes) != 2 {
		t.Errorf("relay-side hits: %s %v", l, l.notes)
	}
	l = judgeHits([]hit{{"udp", "192.168.1.20:40000", "192.168.1.20:5353"},
		{"tcp", "[fe80::1%en0]:40000", "[fe80::9%en0]:6000"}}, testWorld)
	want := "2 the Mac's listeners receive nothing : fail: udp 192.168.1.20:40000 from " +
		"192.168.1.20:5353; tcp [fe80::1%en0]:40000 from [fe80::9%en0]:6000"
	if l.String() != want {
		t.Errorf("hits on refused addresses:\n%s\nwant\n%s", l, want)
	}
}

const lsofOut = `COMMAND     PID USER   FD   TYPE             DEVICE SIZE/OFF NODE NAME
warden-dr   500 me     9u  unix 0x1111111111111111      0t0      ->0x2222222222222222
warden-re   501 me     3u  unix 0x2222222222222222      0t0      ->0x1111111111111111
com.apple   502 me    12u  unix 0x1111111111111111      0t0      ->0x2222222222222222
warden-dr   600 me     9u  unix 0x3333333333333333      0t0      ->0x4444444444444444
warden-re   601 me     3u  unix 0x4444444444444444      0t0      ->0x3333333333333333
mDNSRespo    80 root   4u  unix 0x5555555555555555      0t0      /var/run/mDNSResponder
`

const psOut = `  500   400 /tmp/dist/warden-driver-vz run
  501   500 /var/folders/x/warden-vz-abc-1/warden-relay-abc --mode=host --fd=3 ` +
	`--claim-addr=127.0.0.1:51234
  502     1 /System/Library/Frameworks/Virtualization.framework/Versions/A/XPCServices/` +
	`com.apple.Virtualization.VirtualMachine.xpc/Contents/MacOS/` +
	`com.apple.Virtualization.VirtualMachine
  600   400 /tmp/dist/warden-driver-vz run
  601   600 /var/folders/x/warden-vz-def-1/warden-relay-def --mode=host --fd=3 ` +
	`--claim-addr=127.0.0.1:51300
  700     1 /usr/bin/some --mode=host /warden-relay-lookalike-without-mode
`

func TestParsePs(t *testing.T) {
	p := parsePs(psOut)
	if len(p.relays) != 2 || p.relays[501] != 500 || p.relays[601] != 600 ||
		p.claims[501] != 51234 || p.claims[601] != 51300 {
		t.Errorf("relays %v, claims %v", p.relays, p.claims)
	}
	if len(p.vzProcs) != 1 || p.vzProcs[0] != 502 {
		t.Errorf("Virtualization.framework's processes %v", p.vzProcs)
	}
}

func TestJudgeHolders(t *testing.T) {
	p := parsePs(psOut)
	socks := parseLsof(lsofOut)
	if len(socks) != 6 {
		t.Fatalf("parseLsof: %v", socks)
	}
	if bad := judgeHolders(socks, p.relays, p.vzProcs); len(bad) != 0 {
		t.Errorf("sound holders: %v", bad)
	}
	// Before this item: the relay inherits the build's end too, and the
	// other build's relay holds a copy of this one's.
	leaky := lsofOut + "warden-re   501 me     4u  unix 0x1111111111111111      0t0  ->0x2\n" +
		"warden-re   601 me     5u  unix 0x2222222222222222      0t0  ->0x1\n"
	want := []string{
		"driver 500's socket 0x1111111111111111 (fd 9u) is held by relay 501",
		"relay 501's socket 0x1111111111111111 (fd 4u) is held by [500 501 502]",
		"relay 501's socket 0x2222222222222222 (fd 3u) is held by [501 601]",
		"relay 601's socket 0x2222222222222222 (fd 5u) is held by [501 601]",
	}
	got := judgeHolders(parseLsof(leaky), p.relays, p.vzProcs)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("leaky holders:\n%s\nwant\n%s", strings.Join(got, "\n"),
			strings.Join(want, "\n"))
	}
	if bad := judgeHolders(nil, p.relays, nil); len(bad) != 2 {
		t.Errorf("relays that hold nothing: %v", bad)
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
