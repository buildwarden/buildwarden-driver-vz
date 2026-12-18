package main

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// TestSocketRefused: of a VM socket that did not open, ENODEV and EPERM
// are kept as such, the two the judge passes on (q6); any other error is
// kept apart, never read as either.
func TestSocketRefused(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{syscall.ENODEV, report.VsockNoDevice},
		{fmt.Errorf("socket: %w", syscall.EPERM), report.VsockNotPermitted},
		{syscall.EACCES, report.VsockNoSocket},
		{syscall.EPROTONOSUPPORT, report.VsockNoSocket},
		{syscall.EAFNOSUPPORT, report.VsockNoSocket},
		{errors.New("anything"), report.VsockNoSocket},
	} {
		got := socketRefused(tc.err)
		if got.Seen != tc.want || got.Err != tc.err.Error() {
			t.Errorf("socketRefused(%v) = %+v, want %q and the error", tc.err, got, tc.want)
		}
	}
}

// TestConnectEnd: only a refusal (ECONNREFUSED, or EAGAIN, as macOS reports
// a refused VM-socket connect; q6), a reset or no answer within the wait are
// read as the connect's end with nothing accepted; any other error of the
// connect is kept apart, and a step of the probe's own is never an end of
// the connect (q5).
func TestConnectEnd(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, report.VsockConnected},
		{syscall.ECONNREFUSED, report.VsockRefused},
		{fmt.Errorf("connect: %w", syscall.EAGAIN), report.VsockRefused},
		{fmt.Errorf("connect: %w", syscall.ECONNRESET), report.VsockReset},
		{syscall.ETIMEDOUT, report.VsockTimeout},
		{os.ErrDeadlineExceeded, report.VsockTimeout},
		{syscall.EHOSTUNREACH, report.VsockConnectFailed},
		{syscall.EBADF, report.VsockConnectFailed},
		{errors.New("anything"), report.VsockConnectFailed},
	} {
		got := connectEnd(tc.err)
		if got.Seen != tc.want {
			t.Errorf("connectEnd(%v) = %q, want %q", tc.err, got.Seen, tc.want)
		}
		if tc.err != nil && got.Err != tc.err.Error() {
			t.Errorf("connectEnd(%v) keeps %q, want the error", tc.err, got.Err)
		}
	}
	o := vsockProbeError("making the socket non-blocking", syscall.EBADF)
	if o.Seen != report.VsockProbeError ||
		o.Err != "making the socket non-blocking: "+syscall.EBADF.Error() {
		t.Errorf("vsockProbeError = %+v", o)
	}
}
