//go:build darwin

package vz

import (
	"bytes"
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// hostProcesses is the Mac's process table, read with sysctl.
var hostProcesses = processes{
	started:    processStarted,
	executable: processExecutable,
	kill:       killProcessID,
}

// procZombie is a process's state once it has exited and is not yet
// collected by its parent (SZOMB): it runs nothing, and counts as gone.
const procZombie = 5

func processStarted(pid int) (string, bool, error) {
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return "", false, err
	}
	for i := range kps {
		p := &kps[i].Proc
		if int(p.P_pid) == pid && p.P_stat != procZombie {
			return startTime(p), true, nil
		}
	}
	return "", false, nil
}

// startTime is a process's start time as the state file holds it.
func startTime(p *unix.ExternProc) string {
	return fmt.Sprintf("%d.%06d", p.P_starttime.Sec, p.P_starttime.Usec)
}

// processExecutable is the path the process pid was executed from, which
// kern.procargs2 holds after the argument count.
func processExecutable(pid int) (string, error) {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", fmt.Errorf("reading the executable of process %d: %w", pid, err)
	}
	if len(buf) <= 4 {
		return "", fmt.Errorf("reading the executable of process %d: no path", pid)
	}
	path := buf[4:]
	if i := bytes.IndexByte(path, 0); i >= 0 {
		path = path[:i]
	}
	return string(path), nil
}

func killProcessID(pid int) error {
	if err := unix.Kill(pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	return nil
}
