package main

import (
	"errors"
	"os"
	"syscall"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// socketRefused is what a VM socket that did not open shows: ENODEV (the
// family has no device) and EPERM (the protocol is not permitted to the
// build) are kept as such; any other error as VsockNoSocket, which the judge
// does not read as either.
func socketRefused(err error) report.Obs {
	switch {
	case errors.Is(err, syscall.ENODEV):
		return report.Obs{Seen: report.VsockNoDevice, Err: err.Error()}
	case errors.Is(err, syscall.EPERM):
		return report.Obs{Seen: report.VsockNotPermitted, Err: err.Error()}
	}
	return report.Obs{Seen: report.VsockNoSocket, Err: err.Error()}
}

// connectEnd is what the end of a VM-socket connect shows: err is the
// connect's own result (nil when the Mac accepted it), never an error of a
// step of the probe's around it, which vsockProbeError reports instead.
// Only a refusal (ECONNREFUSED, or EAGAIN, which macOS gives for a refused
// VM-socket connect), a reset or no answer within the wait are the
// connect's known ends with nothing accepted; any other error is kept as
// VsockConnectFailed, which the judge does not read as a refusal.
func connectEnd(err error) report.Obs {
	switch {
	case err == nil:
		return report.Obs{Seen: report.VsockConnected}
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.EAGAIN):
		return report.Obs{Seen: report.VsockRefused, Err: err.Error()}
	case errors.Is(err, syscall.ECONNRESET):
		return report.Obs{Seen: report.VsockReset, Err: err.Error()}
	case errors.Is(err, syscall.ETIMEDOUT), errors.Is(err, os.ErrDeadlineExceeded):
		return report.Obs{Seen: report.VsockTimeout, Err: err.Error()}
	}
	return report.Obs{Seen: report.VsockConnectFailed, Err: err.Error()}
}

// vsockProbeError is a step of the probe's own around a VM-socket connect
// that failed (step names it), so the connect was not tried as it should be.
func vsockProbeError(step string, err error) report.Obs {
	return report.Obs{Seen: report.VsockProbeError, Err: step + ": " + err.Error()}
}
