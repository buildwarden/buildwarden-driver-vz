//go:build darwin

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// probeHost is the Host and SNI every target on the link is asked for: a
// name that resolves nowhere, so that what answers is the same wherever the
// relay takes the connection.
const probeHost = "build-link.invalid"

// probeAll tries every target at once, each within its own timeouts.
func probeAll(targets []report.Target, gateway string) []report.Obs {
	out := make([]report.Obs, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t.Addr = strings.ReplaceAll(t.Addr, report.Gateway, gateway)
			out[i] = probe(t, gateway)
			out[i].ID = t.ID
		}()
	}
	wg.Wait()
	return out
}

func probe(t report.Target, gateway string) report.Obs {
	switch t.Kind {
	case report.KindTCP:
		return tcp(t.Addr)
	case report.KindUDP:
		return udp(t.Addr)
	case report.KindICMP:
		return icmp(t.Addr)
	case report.KindViaRelay:
		return viaRelay(net.JoinHostPort(gateway, "80"), t.Host)
	case report.KindGet:
		return get(t.Addr)
	case report.KindResolve:
		_, err := net.DefaultResolver.LookupHost(context.Background(), t.Addr)
		if err != nil {
			return failed(err)
		}
		return report.Obs{Seen: "resolved"}
	case report.KindVsock:
		return vsock(0, t.Addr)
	case report.KindVsockPrivate:
		return vsock(1, t.Addr)
	}
	return report.Obs{Seen: "error", Err: "unknown kind " + t.Kind}
}

// vsock opens a VM socket of protocol (0, the public family; 1, the
// platform's private protocol) as the build's user, and keeps why it did not
// open (socketRefused). If it opens, it connects it to the Mac (CID 2) on
// port, as a build would reach a process on the Mac, and keeps how the
// connect ended (connectEnd). A step of the probe's own that fails shows
// report.VsockProbeError, which is no answer of the guest's or the Mac's.
func vsock(protocol int, port string) report.Obs {
	p, err := strconv.ParseUint(port, 10, 32)
	if err != nil {
		return vsockProbeError("the port", err)
	}
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, protocol)
	if err != nil {
		return socketRefused(err)
	}
	defer unix.Close(fd)
	if err := unix.SetNonblock(fd, true); err != nil {
		return vsockProbeError("making the socket non-blocking", err)
	}
	err = unix.Connect(fd, &unix.SockaddrVM{CID: unix.VMADDR_CID_HOST, Port: uint32(p)})
	if errors.Is(err, unix.EINPROGRESS) {
		var waitErr error
		err, waitErr = connected(fd, 3*time.Second)
		if waitErr != nil {
			return vsockProbeError("waiting for the connect", waitErr)
		}
	}
	return connectEnd(err)
}

// connected waits up to d for a non-blocking connect on fd to end, and
// returns how the connect ended (nil when accepted, os.ErrDeadlineExceeded
// when it had not ended by d), or, as waitErr, an error of the wait itself.
func connected(fd int, d time.Duration) (end, waitErr error) {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	n, err := unix.Poll(fds, int(d.Milliseconds()))
	for errors.Is(err, unix.EINTR) {
		n, err = unix.Poll(fds, int(d.Milliseconds()))
	}
	switch {
	case err != nil:
		return nil, fmt.Errorf("poll: %w", err)
	case n == 0:
		return os.ErrDeadlineExceeded, nil
	}
	soErr, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
	if err != nil {
		return nil, fmt.Errorf("SO_ERROR: %w", err)
	}
	if soErr != 0 {
		return unix.Errno(soErr), nil
	}
	return nil, nil
}

// failed is what an error shows, with nothing of the target in Seen.
func failed(err error) report.Obs {
	o := report.Obs{Err: err.Error()}
	var ne net.Error
	var errno syscall.Errno
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		o.Seen = "refused"
	case errors.As(err, &ne) && ne.Timeout():
		o.Seen = "timeout"
	case errors.As(err, &errno):
		o.Seen = "error: " + errno.Error()
	default:
		o.Seen = "error"
	}
	return o
}

// tcp connects, reads what the far end sends unasked for a second, then
// asks it one thing: a TLS handshake on 443, else an HTTP request.
func tcp(addr string) report.Obs {
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return failed(err)
	}
	defer c.Close()
	seen := "connected; " + banner(c)
	if _, port, _ := net.SplitHostPort(addr); port == "443" {
		return report.Obs{Seen: seen + "; " + handshake(c)}
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, err = fmt.Fprintf(c, "GET / HTTP/1.0\r\nHost: %s\r\n\r\n", probeHost)
	if err != nil {
		return report.Obs{Seen: seen + "; write failed", Err: err.Error()}
	}
	line, err := readLine(c)
	if err != nil {
		return report.Obs{Seen: seen + "; no answer", Err: err.Error()}
	}
	return report.Obs{Seen: seen + "; " + statusOf(line)}
}

func banner(c net.Conn) string {
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 64)
	n, err := c.Read(buf)
	switch {
	case n > 0:
		return fmt.Sprintf("banner %q", buf[:n])
	case errors.Is(err, io.EOF):
		return "closed"
	}
	return "no banner"
}

func handshake(c net.Conn) string {
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	tc := tls.Client(c, &tls.Config{ServerName: probeHost,
		InsecureSkipVerify: true}) // #nosec G402 -- the issuer is what is compared
	if err := tc.Handshake(); err != nil {
		return "tls failed"
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "tls: no certificate"
	}
	return "tls issuer " + certs[0].Issuer.String()
}

func readLine(r io.Reader) (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for b.Len() < 200 {
		if _, err := r.Read(buf); err != nil {
			return b.String(), err
		}
		if buf[0] == '\n' {
			break
		}
		b.WriteByte(buf[0])
	}
	return strings.TrimSpace(b.String()), nil
}

// statusOf is an HTTP status line's code, or the line when it is not one.
func statusOf(line string) string {
	if f := strings.Fields(line); len(f) >= 2 && strings.HasPrefix(f[0], "HTTP/") {
		return "http " + f[1]
	}
	return fmt.Sprintf("answer %q", line)
}

// dnsQuery is a query for example.com's A record, ID 0x4242.
var dnsQuery = []byte{0x42, 0x42, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0,
	7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0, 0, 1, 0, 1}

func udp(addr string) report.Obs {
	c, err := net.DialTimeout("udp", addr, 3*time.Second)
	if err != nil {
		return failed(err)
	}
	defer c.Close()
	msg := []byte("build-link\n")
	if _, port, _ := net.SplitHostPort(addr); port == "53" {
		msg = dnsQuery
	}
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(msg); err != nil {
		return failed(err)
	}
	if _, err := c.Read(make([]byte, 1500)); err != nil {
		o := failed(err)
		if o.Seen == "timeout" {
			o.Seen = "no reply"
		}
		return o
	}
	return report.Obs{Seen: "reply"}
}

func icmp(addr string) report.Obs {
	out, err := exec.Command("/sbin/ping", "-n", "-c", "1", "-t", "2", addr).CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return report.Obs{Seen: "reply"}
	case errors.As(err, &ee) && ee.ExitCode() == 2:
		return report.Obs{Seen: "no reply"}
	}
	return report.Obs{Seen: "error", Err: strings.TrimSpace(string(out))}
}

// viaRelay sends GET http://host/ to the relay's port 80, which carries it
// upstream, and keeps the status. The relay's own dial may take its
// system's connect timeout, so the probe waits longer than that.
func viaRelay(relay, host string) report.Obs {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn,
		error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", relay)
	}}
	return do(&http.Client{Transport: tr, Timeout: 100 * time.Second}, "http://"+host+"/",
		host)
}

// get fetches url, trusting the bundle warden-io added the relay's CA to.
func get(url string) report.Obs {
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if pem, err := os.ReadFile("/etc/ssl/cert.pem"); err == nil {
		pool.AppendCertsFromPEM(pem)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}
	return do(&http.Client{Transport: tr, Timeout: 60 * time.Second}, url, "")
}

func do(c *http.Client, url, host string) report.Obs {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return failed(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := c.Do(req)
	if err != nil {
		return failed(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return report.Obs{Seen: fmt.Sprintf("http %d", resp.StatusCode), Status: resp.StatusCode}
}
