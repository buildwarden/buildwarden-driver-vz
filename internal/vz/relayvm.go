package vz

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/relaysource"
	"github.com/buildwarden/buildwarden/relaycfg"
)

// relayLogName is the relay VM's console in the build's output directory, one
// of the two files a driver may write there.
const relayLogName = "relay.log"

// machine is a started VM.
type machine interface {
	Stop() error
	// Wait returns once the VM has stopped: nil when it powered off or Stop
	// stopped it, else why Virtualization.framework did.
	Wait() error
}

// bootLinuxVM and bootMacOSVM make and start a VM; tests replace them.
var (
	bootLinuxVM = func(cfg linuxVMConfig) (machine, error) {
		return started(newLinuxVM(cfg))
	}
	bootMacOSVM = func(cfg macOSVMConfig) (machine, error) {
		return started(NewMacOSVM(cfg))
	}
)

func started(vm *VM, err error) (machine, error) {
	if err != nil {
		return nil, err
	}
	if err := vm.Start(); err != nil {
		return nil, err
	}
	return vm, nil
}

var (
	// relayWait bounds the wait for the relay's start line, and then the wait
	// for its claim endpoint to accept; tests replace it.
	relayWait = driver.ClaimTimeout
	// relayRedial is how long the driver waits before it tries the claim
	// endpoint again.
	relayRedial = 250 * time.Millisecond
	// noRouteWait is how long "no route to host" may be the claim endpoint's
	// only answer before the driver gives up on it. macOS's Local Network
	// privacy gives it at once and every time; the wait is for one that
	// passes, just after the VM took its address.
	noRouteWait = 10 * time.Second
	// relayStopWait bounds the wait for a VM that was told to stop.
	relayStopWait = 10 * time.Second
	// dialRelay connects to the claim endpoint; tests replace it.
	dialRelay = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
)

// consoleDrain is how long a stopped VM's console is still read. Its end
// comes only once every process that held the pipe has closed it, and one of
// them is Virtualization.framework's own.
const consoleDrain = time.Second

// relayBoot is what the relay VM boots with, and what the driver reports of
// it.
type relayBoot struct {
	kernel, initrd string
	size           relaysource.VMSize
	// logDir is the build's output directory, where relay.log goes.
	logDir, token string
	env           *relaycfg.Environment
}

// relayVMConfig is what a build asks of the VM constructor for its relay
// (docs/guide.md, "The build link"). panic=-1 turns a kernel's panic into a
// reset, which Virtualization.framework does not give a VM: it stops, and
// never boots twice with one token.
func relayVMConfig(b relayBoot, linkFD, consoleFD int) linuxVMConfig {
	return linuxVMConfig{CPUs: b.size.CPUs, MemoryMB: b.size.MemoryMiB,
		KernelPath: b.kernel, InitrdPath: b.initrd,
		Cmdline: "console=hvc0 panic=-1 warden.claim_token=" + b.token,
		LinkFD:  linkFD, ConsoleFD: consoleFD}
}

// relayVM is a build's running relay VM.
type relayVM struct {
	vm      machine
	console *console
	start   *startLine
	// log is relay.log's path.
	log string
	// done is closed once the VM has stopped and its console was read to its
	// end; err, set before that, is the VM's Wait.
	done chan struct{}
	err  error
}

// startRelayVM boots the relay VM on linkFD, its end of the build's socket
// pair, its console going to relay.log, and to stderr when verbose, with the
// claim token replaced.
func startRelayVM(b relayBoot, linkFD int, verbose bool) (*relayVM, error) {
	r := &relayVM{start: newStartLine(), done: make(chan struct{}),
		log: filepath.Join(b.logDir, relayLogName)}
	log, err := os.Create(r.log)
	if err != nil {
		return nil, fmt.Errorf("creating the relay VM's log: %w", err)
	}
	outs := []io.Writer{log, r.start}
	if verbose {
		outs = append(outs, os.Stderr)
	}
	r.console = newConsole(b.token, outs...)
	out, in, err := os.Pipe()
	if err != nil {
		log.Close()
		return nil, fmt.Errorf("making the relay VM's console: %w", err)
	}
	// Fd makes the end the VM writes to a blocking one, so that a console
	// that is read slowly waits and loses nothing. The end read here stays
	// non-blocking, which its deadline needs.
	r.vm, err = bootLinuxVM(relayVMConfig(b, linkFD, int(in.Fd())))
	if err != nil {
		in.Close()
		out.Close()
		log.Close()
		return nil, fmt.Errorf("starting the relay VM: %w", err)
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		_, _ = io.Copy(r.console, out)
	}()
	go func() {
		defer close(r.done)
		r.err = r.vm.Wait()
		in.Close()
		_ = out.SetReadDeadline(time.Now().Add(consoleDrain))
		<-read
		out.Close()
		r.console.close()
		log.Close()
	}()
	return r, nil
}

// stop stops the VM and returns once relay.log is complete, or, with a
// warning, when the VM has not stopped within relayStopWait. An error of Stop
// alone is none: the VM may have stopped by itself just before. Stop is not
// waited for beside that: it returns only once Virtualization.framework
// answers, which nothing bounds.
func (r *relayVM) stop() {
	answer := make(chan error, 1)
	go func() { answer <- r.vm.Stop() }()
	select {
	case <-r.done:
		return
	case <-time.After(relayStopWait):
	}
	why := ""
	select {
	case err := <-answer:
		if err != nil {
			why = ": " + err.Error()
		}
	default:
	}
	fmt.Fprintf(os.Stderr, "[warden] warning: the relay VM did not stop within %d s, and "+
		"ends with the driver%s\n", int(relayStopWait.Seconds()), why)
}

// stopped says that the VM stopped by itself, how, and what its console said
// last, which is its own reason: the image's init, or its kernel, writes why
// a boot stopped before it powers the machine off (LINUXVM-22). when, which
// may be empty, says what it stopped before. It is called once done is
// closed.
func (r *relayVM) stopped(when string) string {
	how := "it powered off"
	if r.err != nil {
		how = "Virtualization.framework stopped it: " + r.err.Error()
	}
	msg := "the relay VM stopped" + when + " (" + how + ")"
	if lines := r.console.lastLines(); len(lines) > 0 {
		msg += ": " + strings.Join(lines, " / ")
	}
	return msg + "; its console is in " + r.log
}

// endpoint waits for the relay's start line and returns the claim endpoint in
// it. Virtualization.framework's NAT says nothing of the lease it gave.
func (r *relayVM) endpoint(ctx context.Context) (netip.AddrPort, error) {
	late := time.NewTimer(relayWait)
	defer late.Stop()
	select {
	case ep := <-r.start.found:
		return ep, nil
	case <-r.done:
		return netip.AddrPort{}, errors.New(r.stopped(" before its relay started"))
	case <-ctx.Done():
		return netip.AddrPort{}, ctx.Err()
	case <-late.C:
		return netip.AddrPort{}, fmt.Errorf("the relay VM printed no start line within "+
			"%d s; its console is in %s", int(relayWait.Seconds()), r.log)
	}
}

// reach connects to ep from this process until it accepts, and sends nothing:
// a Mac that keeps the driver from its own VM would keep warden from it too,
// whose claim then says only that it failed. It gives up after relayWait, or
// once "no route to host" was the only answer for noRouteWait.
func (r *relayVM) reach(ctx context.Context, ep netip.AddrPort) error {
	bound, cancel := context.WithTimeout(ctx, relayWait)
	defer cancel()
	var last error
	var noRoute time.Time // since when it is the only answer
	for {
		c, err := dialRelay(bound, "tcp", ep.String())
		if err == nil {
			return c.Close()
		}
		// The bound ending a connection says nothing of the endpoint.
		if last == nil || bound.Err() == nil {
			last = err
		}
		switch {
		case !errors.Is(last, syscall.EHOSTUNREACH):
			noRoute = time.Time{}
		case noRoute.IsZero():
			noRoute = time.Now()
		case time.Since(noRoute) >= noRouteWait:
			return r.unreachable(ep, last)
		}
		select {
		case <-r.done:
			return errors.New(r.stopped(" before its relay could be claimed"))
		case <-time.After(relayRedial):
			continue
		case <-bound.Done():
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return r.unreachable(ep, last)
	}
}

// unreachable explains an endpoint that never accepted. macOS's Local Network
// privacy refuses a program that may not reach the VM's network with "no
// route to host", at once and every time.
func (r *relayVM) unreachable(ep netip.AddrPort, err error) error {
	if errors.Is(err, syscall.EHOSTUNREACH) {
		return driver.Fixable("allow the app that started warden in System Settings > "+
			"Privacy & Security > Local Network, or run warden from Terminal, which "+
			"macOS exempts",
			"the relay VM has the address %s on VZ's NAT, and this Mac refuses a "+
				"connection to it: no route to host. The likely cause is macOS's "+
				"Local Network privacy", ep.Addr())
	}
	// The address is in the message already, and not in what is under it.
	var op *net.OpError
	if errors.As(err, &op) {
		err = op.Err
	}
	var sys *os.SyscallError
	if errors.As(err, &sys) {
		err = sys.Err
	}
	return fmt.Errorf("cannot connect to the relay VM's claim endpoint %s: %w; its "+
		"console is in %s", ep, err, r.log)
}

// startRelay boots the relay VM on its end of vnet and reports it through
// host, which returns once warden has claimed it. A VM that stops by itself
// before that ends the build at once with what its console said last: as this
// function's error until the relay is reported, then by exited (DRV-48), on
// which warden cancels the claim. On any failure the VM is stopped.
func (d *Driver) startRelay(ctx context.Context, host driver.Host,
	req *driver.BuildRequest, b relayBoot, vnet *VirtualNetwork) (*relayVM, error) {
	r, err := startRelayVM(b, vnet.RelaySocketFD, d.Verbose)
	if err != nil {
		return nil, err
	}
	ep, err := r.endpoint(ctx)
	if err == nil {
		err = r.reach(ctx, ep)
	}
	if err != nil {
		r.stop()
		return nil, err
	}
	stopWatch := driver.WatchExit(host, driver.ExitedRelay, r.done,
		func() string { return r.stopped("") })
	err = host.ClaimRelay(ctx, driver.RelayStarted{
		Claim: driver.ClaimEndpoint{Network: driver.ClaimTCP, Address: ep.String()},
		ClaimValues: driver.ClaimValues{Environment: b.env,
			BuildLink:   req.Link().Claim(),
			UpstreamDNS: driver.UpstreamDNS(req.DNS)},
		GuestOS:     "darwin",
		OldRelayFix: oldRelayFix,
	})
	// First, so that the stop below, or the build's own, is not reported as
	// an exit.
	stopWatch()
	if err != nil {
		r.stop()
		return nil, err
	}
	return r, nil
}

// startLine watches a console for the relay's start line and gives the claim
// endpoint in it once.
type startLine struct {
	mu    sync.Mutex
	line  []byte
	found chan netip.AddrPort // holds one
	over  bool
}

func newStartLine() *startLine { return &startLine{found: make(chan netip.AddrPort, 1)} }

// maxLine is the most of one line that is kept: a console that never ends a
// line does not grow without bound.
const maxLine = 8 << 10

// Write never fails. A line is judged once it is whole, since an address cut
// between two writes can read as another.
func (s *startLine) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for rest := p; !s.over && len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte("\n"))
		s.line = append(s.line, part...)
		if over := len(s.line) - maxLine; over > 0 {
			s.line = bytes.Clone(s.line[over:])
		}
		if !whole {
			break
		}
		if ep, ok := RelayEndpoint(string(s.line)); ok {
			s.found <- ep
			s.over = true
		}
		s.line, rest = nil, after
	}
	return len(p), nil
}

var endpointRE = regexp.MustCompile(`(?:^|[^0-9.])([0-9.]+:8301)(?:[^0-9]|$)`)

// RelayEndpoint is the claim endpoint in line when it is the relay's start
// line, which holds "mode vm" and <address>:8301 (LINUXVM-20). The relay
// image has no IPv6.
func RelayEndpoint(line string) (netip.AddrPort, bool) {
	if !strings.Contains(line, "mode vm") {
		return netip.AddrPort{}, false
	}
	m := endpointRE.FindStringSubmatch(line)
	if m == nil {
		return netip.AddrPort{}, false
	}
	ep, err := netip.ParseAddrPort(m[1])
	return ep, err == nil && ep.Addr().Is4() && !ep.Addr().IsUnspecified()
}
