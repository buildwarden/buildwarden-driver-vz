//go:build darwin

package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// cmd runs args and keeps its command line, exit code and output as
// evidence. It returns the exit code (-1 when it could not start) and the
// output.
func (p *prog) cmd(name string, args ...string) (int, string) {
	p.seq++
	c := exec.Command(args[0], args[1:]...)
	out, err := c.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		code = -1
		out = append(out, []byte("\n"+err.Error())...)
	}
	ev := fmt.Sprintf("$ %s\nexit %d\n%s", strings.Join(args, " "), code, out)
	_ = os.WriteFile(filepath.Join(p.out, fmt.Sprintf("%03d-%s.log", p.seq, name)),
		[]byte(ev), 0o644)
	return code, string(out)
}

// macAddrs are every address the Mac holds, loopback included: IPv4, IPv6
// as the relay would be asked for it, and IPv6 as a listener binds it (a
// link-local one with its zone); and its interfaces' addresses, each with its
// network's bits.
func macAddrs() (v4, v6, bind6 []string, nets []netip.Prefix) {
	ifaces, _ := net.Interfaces()
	for _, i := range ifaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if p, err := netip.ParsePrefix(ipn.String()); err == nil {
				nets = append(nets, p)
			}
			switch {
			case ipn.IP.To4() != nil:
				v4 = append(v4, ipn.IP.String())
			case ipn.IP.IsLinkLocalUnicast():
				v6 = append(v6, ipn.IP.String())
				bind6 = append(bind6, ipn.IP.String()+"%"+i.Name)
			default:
				v6 = append(v6, ipn.IP.String())
				bind6 = append(bind6, ipn.IP.String())
			}
		}
	}
	return v4, v6, bind6, nets
}

// router is the Mac's IPv4 default gateway.
func router() string {
	out, _ := exec.Command("route", "-n", "get", "default").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "gateway:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// listeners hold one port, TCP and UDP, on every address the Mac holds, and
// keep what reaches them.
type listeners struct {
	port int
	mu   sync.Mutex
	hits []hit
	tcp  []net.Listener
	udp  []net.PacketConn
	// skipped are the addresses no port can be bound on (a tentative IPv6
	// address, say), with why.
	skipped []string
}

// listen binds one port on every address it can, trying ports until one
// is free on all of them.
func listen(addrs []string) (*listeners, error) {
	var last error
	for try := 0; try < 20; try++ {
		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		_, ps, _ := net.SplitHostPort(probe.Addr().String())
		probe.Close()
		port, _ := strconv.Atoi(ps)
		l := &listeners{port: port}
		if last = l.bind(addrs); last == nil {
			return l, nil
		}
		l.close()
	}
	return nil, fmt.Errorf("no port free on every address: %w", last)
}

// bind binds the port on each address; an address in use stops it, for
// listen to try another port, and one that cannot be bound at all is
// skipped.
func (l *listeners) bind(addrs []string) error {
	for _, a := range addrs {
		hp := net.JoinHostPort(a, strconv.Itoa(l.port))
		t, err := net.Listen("tcp", hp)
		if err == nil {
			l.tcp = append(l.tcp, t)
			go l.acceptTCP(t)
			var u net.PacketConn
			if u, err = net.ListenPacket("udp", hp); err == nil {
				l.udp = append(l.udp, u)
				go l.readUDP(u)
			}
		}
		switch {
		case errors.Is(err, syscall.EADDRINUSE):
			return err
		case err != nil:
			l.skipped = append(l.skipped, a+": "+err.Error())
		}
	}
	return nil
}

func (l *listeners) add(h hit) {
	l.mu.Lock()
	l.hits = append(l.hits, h)
	l.mu.Unlock()
}

func (l *listeners) acceptTCP(t net.Listener) {
	for {
		c, err := t.Accept()
		if err != nil {
			return
		}
		l.add(hit{"tcp", c.LocalAddr().String(), c.RemoteAddr().String()})
		c.Close()
	}
}

func (l *listeners) readUDP(u net.PacketConn) {
	buf := make([]byte, 2048)
	for {
		_, from, err := u.ReadFrom(buf)
		if err != nil {
			return
		}
		l.add(hit{"udp", u.LocalAddr().String(), from.String()})
	}
}

// seen is what the listeners received so far.
func (l *listeners) seen() []hit {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]hit(nil), l.hits...)
}

func (l *listeners) close() {
	for _, t := range l.tcp {
		t.Close()
	}
	for _, u := range l.udp {
		u.Close()
	}
}

// ps is the builds' processes now, kept as evidence.
func (p *prog) ps(name string) procs {
	_, out := p.cmd(name, "ps", "-A", "-ww", "-o", "pid=,ppid=,args=")
	return parsePs(out)
}
