//go:build unix

package vz

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/drivercmd"
	"github.com/buildwarden/buildwarden/driver/relaysource"
)

// fakeVM is a started VM whose life is one function's: it stops when that
// returns, with its error. onStop, if any, is called at each Stop.
type fakeVM struct {
	once          sync.Once
	stop, stopped chan struct{}
	err           error
	onStop        func()
}

func newFakeVM(run func(stop <-chan struct{}) error, onStop func()) *fakeVM {
	vm := &fakeVM{stop: make(chan struct{}), stopped: make(chan struct{}), onStop: onStop}
	go func() {
		defer close(vm.stopped)
		vm.err = run(vm.stop)
	}()
	return vm
}

func (vm *fakeVM) Stop() error {
	if vm.onStop != nil {
		vm.onStop()
	}
	vm.once.Do(func() { close(vm.stop) })
	return nil
}

func (vm *fakeVM) Wait() error { <-vm.stopped; return vm.err }

// relayScript is what a relay VM does: it writes to its console, and stops
// when it returns.
type relayScript func(console io.Writer, stop <-chan struct{}) error

// says is a relay VM that prints text and then runs until it is stopped.
func says(text string) relayScript {
	return func(console io.Writer, stop <-chan struct{}) error {
		_, _ = io.WriteString(console, text)
		<-stop
		return nil
	}
}

// useRelayVM makes the relay VM one that runs script, and returns the
// configuration it is booted with and calls onStop when it is stopped. As
// Virtualization.framework does, it holds the console by a descriptor of its
// own.
func useRelayVM(t *testing.T, script relayScript, onStop func()) *linuxVMConfig {
	t.Helper()
	var got linuxVMConfig
	replace(t, &bootLinuxVM, func(cfg linuxVMConfig) (machine, error) {
		got = cfg
		flags, err := unix.FcntlInt(uintptr(cfg.ConsoleFD), unix.F_GETFL, 0)
		if err != nil {
			return nil, err
		}
		if flags&unix.O_NONBLOCK != 0 {
			t.Error("the console's end is non-blocking: a VM that writes fast loses lines")
		}
		fd, err := unix.Dup(cfg.ConsoleFD)
		if err != nil {
			return nil, err
		}
		console := os.NewFile(uintptr(fd), "console")
		return newFakeVM(func(stop <-chan struct{}) error {
			defer console.Close()
			return script(console, stop)
		}, onStop), nil
	})
	return &got
}

// useDial makes the claim endpoint answer each connection with verdict.
func useDial(t *testing.T, verdict func(addr string) error) {
	t.Helper()
	replace(t, &relayRedial, time.Millisecond)
	replace(t, &dialRelay, func(_ context.Context, network, addr string) (net.Conn, error) {
		if err := verdict(addr); err != nil {
			return nil, &net.OpError{Op: "dial", Net: network,
				Err: os.NewSyscallError("connect", err)}
		}
		c, _ := net.Pipe()
		return c, nil
	})
}

func accepts(string) error { return nil }

// claimHost is a warden whose claim of the relay ends as claim says; it
// records what the driver reports as exited.
type claimHost struct {
	driver.Host
	claim  func(r driver.RelayStarted) error
	exited chan string
}

func newClaimHost(claim func(driver.RelayStarted) error) *claimHost {
	return &claimHost{claim: claim, exited: make(chan string, 2)}
}

func (h *claimHost) ClaimRelay(_ context.Context, r driver.RelayStarted) error {
	return h.claim(r)
}

func (h *claimHost) Exited(which driver.ExitedPart, detail string) {
	h.exited <- string(which) + ": " + detail
}

// noClaim is a warden that must not hear of the relay.
func noClaim(t *testing.T) *claimHost {
	return newClaimHost(func(driver.RelayStarted) error {
		t.Error("the relay was reported")
		return errors.New("reported")
	})
}

// startFakeRelay is startRelay with the token "tok"; it returns relay.log's
// path too.
func startFakeRelay(t *testing.T, ctx context.Context, h driver.Host) (*relayVM, string,
	error) {
	t.Helper()
	out := t.TempDir()
	r, err := (&Driver{}).startRelay(ctx, h, &driver.BuildRequest{},
		relayBoot{logDir: out, token: "tok"}, newNetwork(t))
	return r, filepath.Join(out, "relay.log"), err
}

func contents(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A relay VM that stops before its start line, or before its claim endpoint
// accepted, ends the build with what its console said last; the token is
// replaced there and in relay.log, and warden never hears of the relay.
func TestRelayStopsBeforeItIsReported(t *testing.T) {
	for _, tc := range []struct {
		name, text, when, how string
		err                   error
	}{
		{"before its relay, powered off", "cmdline tok\ninit: no lease\n",
			" before its relay started", "it powered off", nil},
		{"before its relay, stopped by the framework", "cmdline tok\ninit: no lease\n",
			" before its relay started", "Virtualization.framework stopped it: an internal error",
			errors.New("an internal error")},
		{"before its endpoint accepts", startLineText + "\ninit: relay ended\n",
			" before its relay could be claimed", "it powered off", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dialled := make(chan struct{})
			var once sync.Once
			useDial(t, func(string) error {
				once.Do(func() { close(dialled) })
				return syscall.ECONNREFUSED
			})
			useRelayVM(t, func(console io.Writer, _ <-chan struct{}) error {
				_, _ = io.WriteString(console, tc.text)
				if strings.Contains(tc.text, "mode vm") {
					<-dialled
				}
				return tc.err
			}, nil)
			h := noClaim(t)
			_, log, err := startFakeRelay(t, context.Background(), h)
			shown := strings.ReplaceAll(tc.text, "tok", "<claim token>")
			want := "the relay VM stopped" + tc.when + " (" + tc.how + "): " +
				strings.ReplaceAll(strings.TrimSpace(shown), "\n", " / ") +
				"; its console is in " + log
			if fmt.Sprint(err) != want {
				t.Errorf("%v, want %s", err, want)
			}
			if got := contents(t, log); got != shown {
				t.Errorf("relay.log is %q, want %q", got, shown)
			}
			if len(h.exited) != 0 {
				t.Errorf("exited %q", <-h.exited)
			}
		})
	}
}

// A relay VM that stops while warden claims it is reported once, by exited
// (DRV-48), with how it stopped and its last lines.
func TestRelayStopsBeforeItsClaim(t *testing.T) {
	useDial(t, accepts)
	die := make(chan struct{})
	useRelayVM(t, func(console io.Writer, _ <-chan struct{}) error {
		_, _ = io.WriteString(console, startLineText+"\n")
		<-die
		_, _ = io.WriteString(console, "init: tok: relay ended")
		return nil
	}, nil)
	h := newClaimHost(nil)
	var got string
	h.claim = func(driver.RelayStarted) error { // warden cancels the claim
		close(die)
		select {
		case got = <-h.exited:
		case <-time.After(20 * time.Second):
		}
		return errors.New("the relay exited before it was claimed")
	}
	_, log, err := startFakeRelay(t, context.Background(), h)
	if err == nil {
		t.Error("no error from a relay that was not claimed")
	}
	want := "relay: the relay VM stopped (it powered off): " + startLineText +
		" / init: <claim token>: relay ended; its console is in " + log
	if got != want {
		t.Errorf("exited %q, want %q", got, want)
	}
	if len(h.exited) != 0 {
		t.Errorf("exited again: %q", <-h.exited)
	}
}

// panicText is a panic as a kernel with panic=0 writes it; the VM then stays
// up.
const panicText = "[    1.3] Kernel panic - not syncing: why\n[    1.3] Call trace:\n" +
	"[    1.4] ---[ end Kernel panic - not syncing: why ]---\n"

// A relay VM whose kernel panicked never stops by itself, and one that is
// reset boots again with the same token: whenever either happens, the driver
// stops the VM and ends the build with the reason, long before any wait of
// its own does, and relay.log has the panic's trace. It does so too when
// Virtualization.framework does not stop the VM. The console's watch itself
// stops the VM, once, before it reports the end: warden answers exited by
// stopping the build VM first, and a VM left to it would boot on until then.
func TestRelayBootEnds(t *testing.T) {
	const boot = "[    0.1] Run /init as init process\n"
	replace(t, &relayWait, time.Minute)
	replace(t, &panicTrace, 50*time.Millisecond)
	for _, end := range []struct{ name, first, rest, how, last string }{
		{"panic", "", panicText, kernelPanicked, "[    1.3] Kernel panic - not syncing: why"},
		{"reset", boot, boot, kernelBootedAgain, "[    0.1] Run /init as init process"},
	} {
		for _, when := range []string{"before its relay started",
			"before its relay could be claimed", "in the claim", "after the claim"} {
			for _, stops := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s %s, stops %v", end.name, when, stops), func(t *testing.T) {
					replace(t, &relayStopWait, map[bool]time.Duration{true: time.Minute,
						false: 50 * time.Millisecond}[stops])
					text := end.first
					if when != "before its relay started" {
						text += startLineText + "\n"
					}
					die := make(chan struct{})
					var once sync.Once
					now := func() { once.Do(func() { close(die) }) }
					useDial(t, func(string) error {
						if when == "before its relay could be claimed" {
							now()
							return syscall.ECONNREFUSED
						}
						return nil
					})
					if when == "before its relay started" {
						now()
					}
					stuck := make(chan struct{})
					var told atomic.Int32
					useRelayVM(t, func(console io.Writer, stop <-chan struct{}) error {
						_, _ = io.WriteString(console, text)
						<-die
						_, _ = io.WriteString(console, end.rest)
						<-stop
						if !stops {
							<-stuck
						}
						return nil
					}, func() { told.Add(1) })
					toldOnce := func(by string) {
						t.Helper()
						// Stop is not waited for, so the end of a VM that does
						// not stop may be reported just before Stop is called.
						for i := 0; !stops && told.Load() == 0 && i < 5000; i++ {
							time.Sleep(time.Millisecond)
						}
						if n := told.Load(); n != 1 {
							t.Errorf("%s the VM was told to stop %d times, want 1", by, n)
						}
					}
					h := newClaimHost(nil)
					// exited is called before anything but the watch can have
					// stopped the VM: the claim has not failed, nor r.stop run.
					exited := func() (got string) {
						select {
						case got = <-h.exited:
						case <-time.After(20 * time.Second):
						}
						toldOnce("when exited came,")
						return got
					}
					var got string
					h.claim = func(driver.RelayStarted) error {
						if when == "after the claim" {
							return nil
						}
						now()
						got = exited()
						return errors.New("the relay exited before it was claimed")
					}
					r, log, err := startFakeRelay(t, context.Background(), h)
					// What the message puts before how, and which says where it
					// was given.
					says := "the relay VM stopped"
					switch when {
					case "in the claim":
						says = "relay: " + says
					case "after the claim":
						if err != nil {
							t.Fatal(err)
						}
						now()
						got = exited()
						says = "relay: " + says
						r.stop()
					default:
						got = fmt.Sprint(err)
						says += " " + when
					}
					if !strings.HasPrefix(got, says+" ("+end.how+"): ") ||
						!strings.HasSuffix(got, end.last+"; its console is in "+log) {
						t.Errorf("%q, want %q ... %q", got, says+" ("+end.how+")", end.last)
					}
					if len(h.exited) != 0 {
						t.Errorf("exited again: %q", <-h.exited)
					}
					toldOnce("in all,")
					if !strings.HasSuffix(contents(t, log), end.rest) {
						t.Errorf("relay.log is %q", contents(t, log))
					}
					close(stuck)
				})
			}
		}
	}
}

// Once the claim has returned, whichever way, the end of the relay VM that
// the driver itself brings about is not reported; and a claim that failed
// leaves no relay VM running.
func TestNoExitReportedAfterTheClaim(t *testing.T) {
	for name, claim := range map[string]error{"claimed": nil,
		"refused": errors.New("claim refused")} {
		t.Run(name, func(t *testing.T) {
			useDial(t, accepts)
			stops := 0
			useRelayVM(t, says(startLineText+"\n"), func() { stops++ })
			h := newClaimHost(func(driver.RelayStarted) error { return claim })
			r, _, err := startFakeRelay(t, context.Background(), h)
			if !errors.Is(err, claim) {
				t.Fatalf("%v, want %v", err, claim)
			}
			if r != nil {
				if stops != 0 {
					t.Error("the claimed relay was stopped")
				}
				r.stop()
			}
			if stops != 1 {
				t.Errorf("the relay VM was stopped %d times", stops)
			}
			if len(h.exited) != 0 {
				t.Errorf("exited %q", <-h.exited)
			}
		})
	}
}

// What a claim endpoint that never accepts is put down to: "no route to host",
// which macOS's Local Network privacy answers, names that setting; anything
// else is given as it is. A relay that prints no start line is another matter
// and says so. The VM is stopped each time.
func TestRelayThatCannotBeReached(t *testing.T) {
	const ep = "192.168.64.7"
	replace(t, &relayWait, 200*time.Millisecond)
	for _, tc := range []struct {
		name, console string
		dial          error
		msg, fix      string
	}{
		{"no route", startLineText + "\n", syscall.EHOSTUNREACH,
			"the relay VM has the address " + ep + " on VZ's NAT, and this Mac refuses a " +
				"connection to it: no route to host. The likely cause is macOS's Local " +
				"Network privacy",
			"allow the app that started warden in System Settings > Privacy & Security > " +
				"Local Network, or run warden from Terminal, which macOS exempts"},
		{"refused", startLineText + "\n", syscall.ECONNREFUSED,
			"cannot connect to the relay VM's claim endpoint " + ep + ":8301: connection " +
				"refused; its console is in LOG", ""},
		{"no start line", "booting\n", nil,
			"the relay VM printed no start line within 0 s; its console is in LOG", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useDial(t, func(string) error { return tc.dial })
			stops := 0
			useRelayVM(t, says(tc.console), func() { stops++ })
			_, log, err := startFakeRelay(t, context.Background(), noClaim(t))
			if msg := strings.ReplaceAll(msgOf(err), log, "LOG"); msg != tc.msg ||
				fixOf(err) != tc.fix {
				t.Errorf("%q (%s), want %q (%s)", msg, fixOf(err), tc.msg, tc.fix)
			}
			if stops != 1 {
				t.Errorf("the relay VM was stopped %d times", stops)
			}
		})
	}
}

// A relay that is slow to listen is waited for, and warden's stop ends either
// wait at once.
func TestRelayWaits(t *testing.T) {
	tries := 0
	useDial(t, func(string) error {
		if tries++; tries < 4 {
			return syscall.ECONNREFUSED
		}
		return nil
	})
	useRelayVM(t, says(startLineText+"\n"), nil)
	h := newClaimHost(func(driver.RelayStarted) error { return nil })
	r, _, err := startFakeRelay(t, context.Background(), h)
	if err != nil || tries != 4 {
		t.Fatalf("%v after %d connections", err, tries)
	}
	r.stop()

	for name, console := range map[string]string{"the start line": "booting\n",
		"the endpoint": startLineText + "\n"} {
		ctx, cancel := context.WithCancel(context.Background())
		useDial(t, func(string) error { cancel(); return syscall.ECONNREFUSED })
		useRelayVM(t, says(console), nil)
		if name == "the start line" {
			time.AfterFunc(20*time.Millisecond, cancel)
		}
		if _, _, err := startFakeRelay(t, ctx, noClaim(t)); !errors.Is(err, context.Canceled) {
			t.Errorf("stopped in the wait for %s: %v", name, err)
		}
		cancel()
	}
}

// "No route to host" as the endpoint's only answer ends the build after
// noRouteWait, long before relayWait: macOS's Local Network privacy never
// changes its answer by itself. One that passes sooner is ridden out, and
// another answer between two starts the wait again.
func TestNoRouteToTheRelay(t *testing.T) {
	const wait = 300 * time.Millisecond
	replace(t, &relayWait, time.Minute)
	for _, tc := range []struct {
		name string
		// dial answers the connection made at, since the first.
		dial func(at time.Duration) error
		ok   bool
	}{
		{"it persists", func(time.Duration) error { return syscall.EHOSTUNREACH }, false},
		{"it passes", func(at time.Duration) error {
			if at < wait/10 {
				return syscall.EHOSTUNREACH
			}
			return nil
		}, true},
		{"another answer between", func(at time.Duration) error {
			switch {
			case at > wait*3/2:
				return nil
			case at > wait/2 && at < wait*3/4:
				return syscall.ECONNREFUSED
			}
			return syscall.EHOSTUNREACH
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replace(t, &noRouteWait, wait)
			var first time.Time
			useDial(t, func(string) error {
				if first.IsZero() {
					first = time.Now()
				}
				return tc.dial(time.Since(first))
			})
			useRelayVM(t, says(startLineText+"\n"), nil)
			h := newClaimHost(func(driver.RelayStarted) error { return nil })
			r, _, err := startFakeRelay(t, context.Background(), h)
			if r != nil {
				r.stop()
			}
			if took := time.Since(first); !tc.ok && (took < wait || took > relayWait/2) {
				t.Errorf("gave up after %v, want %v", took, wait)
			}
			if tc.ok != (err == nil) || !tc.ok &&
				!strings.Contains(fixOf(err), "Local Network") {
				t.Errorf("%v (%s)", err, fixOf(err))
			}
		})
	}
}

// stuckVM is a VM whose Stop fails, or, with hangs, returns only once the VM
// has stopped, as Virtualization.framework's may; it has stopped once stopped
// is closed.
type stuckVM struct {
	stopped chan struct{}
	hangs   bool
}

func (vm stuckVM) Stop() error {
	if vm.hangs {
		<-vm.stopped
	}
	return errors.New("cannot be stopped")
}
func (vm stuckVM) Wait() error { <-vm.stopped; return nil }

// A relay VM that stopped by itself as it was told to is waited for whatever
// Stop answers, and one that never stops does not keep the build from its end,
// though Stop itself never answers.
func TestRelayStopIsBounded(t *testing.T) {
	for name, tc := range map[string]struct{ gone, hangs bool }{
		"stopped by itself":             {gone: true},
		"never stops":                   {},
		"never stops, nor answers Stop": {hangs: true},
	} {
		gone := tc.gone
		wait := 50 * time.Millisecond
		if gone {
			wait = time.Minute
		}
		replace(t, &relayStopWait, wait)
		vm := stuckVM{make(chan struct{}), tc.hangs}
		replace(t, &bootLinuxVM, func(linuxVMConfig) (machine, error) { return vm, nil })
		r, err := startRelayVM(relayBoot{logDir: t.TempDir()}, -1, false)
		if err != nil {
			t.Fatal(err)
		}
		if gone {
			close(vm.stopped)
		}
		r.stop()
		select {
		case <-r.done:
			if !gone {
				t.Errorf("%s: done", name)
			}
		default:
			if gone {
				t.Errorf("%s: stop returned before the VM's end", name)
			}
		}
		if !gone {
			close(vm.stopped)
			<-r.done
		}
	}
}

// buildHost is a warden that claims the relay, takes the start and stops the
// build at once, and logs each. claimed is what it does before it says claimed: a
// warden writes the relay's certificate then (DRV-92).
type buildHost struct {
	driver.Host
	log     func(string)
	claimed func()
	started driver.RelayStarted
}

func (h *buildHost) ClaimRelay(_ context.Context, r driver.RelayStarted) error {
	h.log("claim")
	h.started = r
	h.claimed()
	return nil
}
func (h *buildHost) Started() error                   { h.log("started"); return nil }
func (h *buildHost) Exited(driver.ExitedPart, string) { h.log("exited") }
func (h *buildHost) Wait(context.Context) string      { h.log("wait"); return driver.StopCompleted }

// buildFixture is a Mac with a prepared image, and a build with body as its
// configuration: the driver, the request, the start message, and the log of
// what happens.
func buildFixture(t *testing.T, body string) (*Driver, *driver.BuildRequest, *driver.Start,
	*[]string) {
	t.Helper()
	useMac(t, 8, 2048)
	cache := &ImageCache{CacheDir: t.TempDir()}
	img := makeImage(t, cache.CacheDir, "macos-1", time.Now())
	if err := os.WriteFile(filepath.Join(img, linkStampName),
		[]byte("WARDEN_LINK_CHANNEL=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	set, _ := settingsOf(t, drivercmd.CmdRun, body)
	relay, err := relaySettings(set)
	if err != nil {
		t.Fatal(err)
	}
	self := process{PID: os.Getpid(), Started: "1", Executable: "/warden-driver-vz"}
	d := &Driver{Cache: cache, relay: relay,
		procs: (&fakeProcesses{procs: []process{self}}).table()}
	log := &[]string{}
	replace(t, &getRelay, func(_ context.Context, q relaysource.Request) (*relaysource.Relay,
		error) {
		*log = append(*log, "get")
		return &relaysource.Relay{Entry: relayEntry, MemoryMiB: 512,
			Files: map[relaysource.RelayRole]relaysource.RelayFile{
				relaysource.RelayKernel:    {Path: filepath.Join(q.Dir, "vmlinuz")},
				relaysource.RelayInitramfs: {Path: filepath.Join(q.Dir, "initramfs")},
			}}, nil
	})
	return d, &driver.BuildRequest{TempDir: t.TempDir(), DNS: addrs("9.9.9.9")},
		&driver.Start{BuildID: reapID, StateFile: filepath.Join(t.TempDir(), "state"),
			DiagnosticsDir: t.TempDir(), ClaimToken: "tok"}, log
}

// One build from end to end, with fake VMs: the relay VM boots the release's
// files, from the build's own directory, on its end of the pair, is found by
// its console and reached; only once warden has claimed it is its certificate made
// trusted in the clone, and not the one an earlier build left in the output directory;
// only then does the build VM boot from the clone, on the other end; both stop when warden says so, the build VM first;
// and nothing is left but relay.log, without the token, and the certificate.
func TestRunOneBuild(t *testing.T) {
	d, req, start, log := buildFixture(t,
		"[driver]\nrelay_cpus = 3\nrelay_memory_mb = 700\n")
	add := func(s string) { *log = append(*log, s) }
	useDial(t, func(addr string) error { add("reach " + addr); return nil })
	relayCfg := useRelayVM(t, says("cmdline tok\n"+startLineText+"\n"),
		func() { add("stop relay") })
	var buildCfg macOSVMConfig
	replace(t, &bootMacOSVM, func(cfg macOSVMConfig) (machine, error) {
		add("boot build")
		buildCfg = cfg
		// The two VMs' ends are the two ends of one pair.
		if _, err := unix.Write(cfg.FileHandleSocketFD, []byte("frame")); err != nil {
			return nil, err
		}
		b := make([]byte, 16)
		if n, _, err := unix.Recvfrom(relayCfg.LinkFD, b, unix.MSG_DONTWAIT); err != nil ||
			!bytes.Equal(b[:n], []byte("frame")) {
			t.Errorf("the relay VM's end received %q, %v", b[:max(n, 0)], err)
		}
		return newFakeVM(func(stop <-chan struct{}) error { <-stop; return nil },
			func() { add("stop build") }), nil
	})
	mac := useFakeMac(t, add)
	file := filepath.Join(start.DiagnosticsDir, "ca.cert.pem")
	earlier, _ := relayCA(t)
	put(t, file, earlier)
	certificate, cert := relayCA(t)
	h := &buildHost{log: add, claimed: func() { put(t, file, certificate) }}
	kept, err := d.Run(context.Background(), req, start, h)
	if err != nil || len(kept) != 0 {
		t.Fatalf("Run = %v, %v", kept, err)
	}
	want := "get, reach 192.168.64.7:8301, claim, attach, detach, boot build, started, " +
		"wait, stop build, stop relay"
	if got := strings.Join(*log, ", "); got != want {
		t.Errorf("the build did\n%s\nwant\n%s", got, want)
	}
	if got := contents(t, filepath.Join(mac.volume, trustFile)); mac.image !=
		buildCfg.DiskImagePath ||
		!strings.Contains(got, fmt.Sprintf("<key>%X</key>", sha1.Sum(cert.Raw))) {
		t.Errorf("%s was attached, the build's disk is %s; the trust file is\n%s", mac.image,
			buildCfg.DiskImagePath, got)
	}
	if got := contents(t, file); got != string(certificate) {
		t.Errorf("the driver changed the certificate: %q", got)
	}
	workDir := filepath.Dir(buildCfg.DiskImagePath)
	if filepath.Dir(workDir) != req.TempDir ||
		relayCfg.KernelPath != filepath.Join(workDir, "vmlinuz") ||
		relayCfg.InitrdPath != filepath.Join(workDir, "initramfs") ||
		relayCfg.CPUs != 3 || relayCfg.MemoryMB != 700 ||
		relayCfg.Cmdline != "console=hvc0 panic=0 warden.claim_token=tok" {
		t.Errorf("the relay VM is %+v, the build's directory %s", *relayCfg, workDir)
	}
	if r := h.started; r.Claim.Network != driver.ClaimTCP ||
		r.Claim.Address != "192.168.64.7:8301" || r.GuestOS != "darwin" ||
		r.OldRelayFix != oldRelayFix || strings.Join(r.ClaimValues.UpstreamDNS, " ") !=
		"9.9.9.9" || r.ClaimValues.Environment == nil {
		t.Errorf("the relay was reported as %+v", r)
	}
	if got := contents(t, filepath.Join(start.DiagnosticsDir, "relay.log")); got !=
		"cmdline <claim token>\n"+startLineText+"\n" {
		t.Errorf("relay.log is %q", got)
	}
	if left, _ := os.ReadDir(req.TempDir); len(left) != 0 {
		t.Errorf("the build left %v", left)
	}
}

func put(t *testing.T, file string, data []byte) {
	t.Helper()
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A build whose certificate cannot be made trusted ends with an error that says why,
// and one that warden stops meanwhile with none. In each the guest does not boot, the
// relay VM stops, and nothing is left on the Mac but what cannot be detached.
func TestRunBootsNoGuestWithoutTheTrust(t *testing.T) {
	earlier, _ := relayCA(t)
	certificate, _ := relayCA(t)
	for _, tc := range []struct {
		name  string
		found []byte // in the output directory before the build
		// claimed is what warden does with the file before it says claimed.
		claimed func(t *testing.T, file string)
		mac     func(m *fakeMac)
		stop    bool // warden's stop comes while the clone is attached
		keep    bool
		want    string // "" is no error
		then    string // what follows the claim
	}{
		{name: "none", claimed: func(*testing.T, string) {},
			want: "ca.cert.pem: no such file or directory"},
		{name: "none, in a build that is kept", keep: true,
			claimed: func(*testing.T, string) {},
			want:    "ca.cert.pem: no such file or directory"},
		{name: "an earlier build's", found: earlier, claimed: func(*testing.T, string) {},
			want: "ca.cert.pem is still an earlier build's"},
		// A directory, since root can read any file.
		{name: "one that cannot be read", want: "ca.cert.pem: is a directory",
			claimed: func(t *testing.T, file string) {
				if err := os.Mkdir(file, 0o700); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "no certificate in it", want: "not in PEM form",
			claimed: func(t *testing.T, file string) { put(t, file, nil) }},
		{name: "the clone cannot be attached", want: "no mountable file systems",
			then: "attach, ", mac: func(m *fakeMac) {
				m.attachErr = errors.New("no mountable file systems")
			}},
		{name: "the clone stays attached", want: "still attached", then: "attach, ",
			mac: func(m *fakeMac) { m.busy = -1 }},
		{name: "stopped while the clone is attached", stop: true, then: "attach, detach, "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, req, start, log := buildFixture(t, "")
			req.KeepVMs = tc.keep
			add := func(s string) { *log = append(*log, s) }
			useDial(t, accepts)
			useRelayVM(t, says(startLineText+"\n"), func() { add("stop relay") })
			replace(t, &bootMacOSVM, func(macOSVMConfig) (machine, error) {
				t.Error("the guest booted")
				return nil, errors.New("booted")
			})
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			m := useFakeMac(t, func(s string) {
				add(s)
				if tc.stop {
					stop()
				}
			})
			if tc.mac != nil {
				tc.mac(m)
			}
			file := filepath.Join(start.DiagnosticsDir, "ca.cert.pem")
			if tc.found != nil {
				put(t, file, tc.found)
			}
			h := &buildHost{log: add, claimed: func() {
				if tc.claimed == nil {
					put(t, file, certificate)
				} else {
					tc.claimed(t, file)
				}
			}}
			kept, err := d.Run(ctx, req, start, h)
			if tc.want == "" {
				if err != nil {
					t.Errorf("Run: %v", err)
				}
			} else {
				wantFixable(t, err, tc.want)
				wantFixable(t, err, "making the relay's certificate trusted")
			}
			if got, want := strings.Join(*log, ", "),
				"get, claim, "+tc.then+"stop relay"; got != want {
				t.Errorf("the build did %s, want %s", got, want)
			}
			left, _ := os.ReadDir(req.TempDir)
			switch {
			case m.attached:
				// Nothing was deleted through the volume that is still mounted.
				if _, err := os.Stat(filepath.Join(m.mnt, "Data", trustFile)); err != nil {
					t.Errorf("the volume of the disk that stayed attached: %v", err)
				}
			case tc.keep:
				if len(kept) != 1 || len(left) != 1 {
					t.Errorf("kept %v, left %v", kept, left)
				}
			case len(left) != 0:
				t.Errorf("the build left %v", left)
			}
		})
	}
}

// Once the release is here, its figure is the floor: a build whose size is
// below it is refused with no VM started, and its work directory removed. A
// size this Mac cannot give is refused before the relay is got.
func TestRunRefusesTheSizeBeforeAnyVM(t *testing.T) {
	for body, want := range map[string][2]string{
		"[driver]\nrelay_memory_mb = 256\n":  {"256 MiB is below the floor of 512 MiB", "get"},
		"[driver]\nrelay_memory_mb = 4096\n": {"the 2048 MiB that Virtualization.framework", ""},
	} {
		d, req, start, log := buildFixture(t, body)
		replace(t, &bootLinuxVM, func(linuxVMConfig) (machine, error) {
			t.Error("the relay VM was started")
			return nil, errors.New("started")
		})
		_, err := d.Run(context.Background(), req, start, nil)
		if !strings.Contains(msgOf(err), want[0]) || strings.Join(*log, ",") != want[1] {
			t.Errorf("%s: %v, after %v", body, err, *log)
		}
		if left, _ := os.ReadDir(req.TempDir); len(left) != 0 {
			t.Errorf("the build left %v", left)
		}
	}
}
