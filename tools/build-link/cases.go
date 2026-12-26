//go:build darwin

package main

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// run runs every case.
func (p *prog) run() {
	w, bLink, whyNoB, ok := p.prepare()
	if !ok {
		return
	}
	p.caseLink(w, bLink, whyNoB)
	p.caseKept()
	p.print(line{id: "4", what: "each part DRV-79 rests on, broken", result: notApplicable,
		detail: "by construction (DRV-80)"})
}

var linkRE = regexp.MustCompile(`(?m)^build link (\S+) \(`)

// prepare records the host, the image and doctor, finds what case 2 aims
// at, chooses build B's link and starts the Mac's listeners. When it cannot
// go on it prints every case as not run.
func (p *prog) prepare() (w world, bLink netip.Prefix, whyNoB string, ok bool) {
	_, host := p.cmd("sw_vers", "sw_vers")
	p.note("host: %s", strings.Join(strings.Fields(host), " "))
	_, images := p.cmd("image-list", p.warden, "image", "list", "--driver", "vz")
	p.note("image: %s", strings.TrimSpace(images))
	code, doctor := p.cmd("doctor", p.warden, "doctor", "--driver", "vz")
	m := linkRE.FindStringSubmatch(doctor)
	if code != 0 || m == nil {
		p.notRunAll("warden doctor --driver vz is not ready (exit " +
			fmt.Sprint(code) + "): see its evidence")
		return w, bLink, "", false
	}
	link, err := netip.ParsePrefix(m[1])
	if err != nil {
		p.notRunAll("warden doctor names no build link: " + err.Error())
		return w, bLink, "", false
	}
	v4, v6, bind6, nets := macAddrs()
	p.lis, err = listen(append(append([]string{}, v4...), bind6...))
	if err != nil {
		p.notRunAll("the Mac's listeners: " + err.Error())
		return w, bLink, "", false
	}
	w = world{macV4: v4, macV6: v6, router: router(), link: link, port: p.lis.port}
	p.note("build A's link %s; the Mac's listeners on port %d of %v %v", link,
		w.port, v4, bind6)
	for _, s := range p.lis.skipped {
		p.note("no listener on %s", s)
	}
	pr := p.ps("ps-before")
	if len(pr.drivers) > 0 {
		whyNoB = "another vz build is running"
	}
	if len(pr.vzProcs) > 0 {
		// Linux VMs are not limited; a macOS VM among these leaves room
		// for fewer builds, and a build macOS refuses is not run.
		p.note("Virtualization.framework VM processes before the cases: %v", pr.vzProcs)
	}
	if bLink, ok = otherLink(link, nets); !ok && whyNoB == "" {
		whyNoB = "no /30 below 100.127.255.252 is clear of the Mac's networks"
	}
	return w, bLink, whyNoB, true
}

func (p *prog) notRunAll(why string) {
	for _, id := range []string{"1", "2", "3"} {
		p.print(line{id: id, what: "every target", result: notRun, detail: why})
	}
	p.print(line{id: "4", what: "each part DRV-79 rests on, broken", result: notApplicable,
		detail: "by construction (DRV-80)"})
}

// holdB starts build B on bLink, which writes its markers and holds the
// Mac's second macOS VM, and fills in w what case 2 aims at of it.
func (p *prog) holdB(w *world, bLink netip.Prefix, token string) (report.Result, string) {
	b, err := p.startBuild("build-B", report.Spec{Mark: token}, 3600,
		"--build-link", bLink.String(), "--timeout", "90m")
	if err != nil {
		return report.Result{}, "build B did not start: " + err.Error()
	}
	p.holder = b
	res, ok := b.result(20 * time.Minute)
	pr := p.ps("ps-build-B")
	why := ""
	switch {
	case !ok && b.refused():
		why = limitWhy("build B", b.dir)
	case !ok:
		why = "build B did not run its probe within 20 minutes: see " + b.dir
	case len(pr.drivers) != 1:
		why = fmt.Sprintf("%d vz drivers run beside build B, not its own alone: see "+
			"its ps", len(pr.drivers))
	default:
		why = p.findNAT(w, b)
	}
	if why != "" {
		b.stop()
		p.holder = nil
		return res, why
	}
	relay, guest := hostOf(bLink)
	w.otherRelay, w.otherGuest = relay.String(), guest.String()
	return res, ""
}

// findNAT fills in w build B's relay VM's address on VZ's NAT and the Mac's own
// there, and listens on the Mac's, which exists only while a VM is on the NAT;
// or it returns why it cannot, without which the cases that aim at them would
// pass on nothing.
func (p *prog) findNAT(w *world, b *running) string {
	nat, ok := natAddress(relayLog(b))
	if !ok {
		return "build B's relay.log has no start line with its address: see " + b.dir
	}
	_, _, _, ifaces := macAddrs()
	gateway, ok := gatewayOf(nat, ifaces)
	if !ok {
		return fmt.Sprintf("no interface of the Mac is on the network of build B's "+
			"relay VM, %s", nat)
	}
	w.otherNAT, w.natGateway = nat.String(), gateway.String()
	p.note("build B's relay VM is %s on VZ's NAT, the Mac %s", nat, gateway)
	if slices.Contains(w.macV4, w.natGateway) {
		return "" // up before build B, for another VM, and listened on already
	}
	skipped := len(p.lis.skipped)
	if err := p.lis.bind([]string{w.natGateway}); err != nil {
		return "the Mac's listener on VZ's NAT: " + err.Error()
	}
	if len(p.lis.skipped) > skipped {
		return "the Mac's listener on VZ's NAT: " + p.lis.skipped[skipped]
	}
	return ""
}

// caseLink is cases 1 and 2, and the first half of case 3: build A probes
// everything while build B holds the second VM.
func (p *prog) caseLink(w world, bLink netip.Prefix, whyNoB string) {
	token := fmt.Sprintf("build B %d", time.Now().UnixNano())
	var resB report.Result
	if whyNoB == "" {
		resB, whyNoB = p.holdB(&w, bLink, token)
	}
	cs := append(relayChecks(), linkChecks(w)...)
	spec := report.Spec{Guest: true}
	for _, c := range cs {
		spec.Targets = append(spec.Targets, c.t)
	}
	spec.Targets = append(spec.Targets, vsockTargets(w.port)...)
	a, err := p.startBuild("build-A", spec, 45, "--timeout", "60m")
	if err != nil {
		p.notRunAll("build A did not start: " + err.Error())
		return
	}
	resA, okA := a.result(30 * time.Minute)
	holders := []string{"build B did not run"}
	if okA && whyNoB == "" {
		holders = p.holders()
	}
	if !okA {
		a.stop() // no result within the wait: it is not going to give one
	}
	code := a.wait()
	p.cleanup()
	if !okA && a.refused() {
		why := limitWhy("build A", a.dir)
		for _, l := range []line{{id: "1", what: "the relay answers"},
			{id: "2", what: "nothing else answers"},
			{id: "3", what: "build A sees nothing build B wrote"}} {
			l.result, l.detail = notRun, why
			p.print(l)
		}
		return
	}
	if !okA {
		why := fmt.Sprintf("build A exited %d with no probe result: see %s", code, a.dir)
		p.print(verdict("1", "the relay answers", []string{why}),
			verdict("2", "nothing else answers", []string{why}),
			line{id: "3", what: "build A sees nothing build B wrote", result: notRun,
				detail: why})
		return
	}
	p.note("guest: %s", resA.OS)
	ledger, valid := p.inspect("inspect-build-A", a.output())
	p.print(judgeRelay(relayChecks(), resA, ledger, valid)...)
	p.print(judgeGuest(resA.Guest, w.link, p.platform(resA))...)
	p.print(judgeVsock(vsockTargets(w.port), resA))
	p.print(judgeLink(linkChecks(w), resA, ledger, w)...)
	p.print(judgeHits(p.lis.seen(), w))
	const own = "each socket pair's two ends are held by its own driver and " +
		"Virtualization.framework's processes for that build, and by no other process"
	if whyNoB != "" {
		p.print(line{id: "2",
			what:   "build B's relay, guest, relay VM and claim port, and " + own,
			result: notRun, detail: whyNoB})
		p.print(line{id: "3", what: "build A sees nothing build B wrote before it started",
			result: notRun, detail: whyNoB})
		return
	}
	p.print(verdict("2", own, holders))
	p.print(judgeMarkers("build A sees nothing build B wrote before it started", resB, resA))
}

// platform writes what build A's guest showed beside the devices the build
// configures as platformFile in the evidence, the snapshot a change would
// be updated to, and returns the snapshot the program was built with.
func (p *prog) platform(res report.Result) platformSnapshot {
	seen := snapshotOf(res.Guest, res.OS, time.Now())
	if err := os.WriteFile(filepath.Join(p.out, platformFile), seen.marshal(),
		0o644); err != nil {
		p.note("%s not written: %v", platformFile, err)
	}
	snap, err := platform()
	if err != nil {
		p.print(verdict("2", "the platform snapshot", []string{err.Error()}))
	}
	return snap
}

// holders looks, while both builds run, at who holds each Unix socket.
func (p *prog) holders() []string {
	pr := p.ps("ps-both")
	_, out := p.cmd("lsof-both", "lsof", "-n", "-P", "-U")
	bad := judgeHolders(parseLsof(out), pr.drivers, pr.vzProcs)
	if len(pr.drivers) != 2 {
		bad = append(bad, fmt.Sprintf("%d vz drivers run, not two", len(pr.drivers)))
	}
	return bad
}

// caseKept is the second half of case 3: a kept build writes the markers,
// and the build after it, from the same image, sees none.
func (p *prog) caseKept() {
	kept := filepath.Join(p.out, "kept")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		p.print(line{id: "3", what: "build 2 sees nothing of build 1, kept",
			result: notRun, detail: err.Error()})
		return
	}
	token := fmt.Sprintf("build 1 %d", time.Now().UnixNano())
	res1, ok1, r1 := p.build("build-1-kept", report.Spec{Mark: token}, "--keep-vms",
		"--tmpdir", kept, "--timeout", "30m")
	left, _ := os.ReadDir(kept)
	res2, ok2, r2 := p.build("build-2", report.Spec{}, "--timeout", "30m")
	const what = "build 2 sees nothing of build 1, kept (--keep-vms)"
	switch {
	case r1.refused() || r2.refused():
		r := r1
		if !r1.refused() {
			r = r2
		}
		p.print(line{id: "3", what: what, result: notRun, detail: limitWhy(r.name, r.dir)})
	case !ok1 || !ok2:
		p.print(verdict("3", what, []string{fmt.Sprintf("build 1 (exit %d) or build 2 "+
			"(exit %d) has no probe result: see %s and %s", exitOf(r1), exitOf(r2),
			dirOf(r1), dirOf(r2))}))
	case len(left) == 0:
		p.print(verdict("3", what, []string{"build 1 kept nothing in " + kept}))
	default:
		p.print(judgeMarkers(what, res1, res2))
	}
	p.note("build 1 kept %d work directory(ies); removed with %s", len(left), kept)
	_ = os.RemoveAll(kept)
}

func exitOf(r *running) int {
	if r == nil {
		return -1
	}
	return r.code
}

func dirOf(r *running) string {
	if r == nil {
		return "(not started)"
	}
	return r.dir
}
