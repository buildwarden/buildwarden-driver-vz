//go:build linux

// Command relay-vm-size is the one program of the initramfs that make
// relay-vm-size builds. As the relay VM's first process it prints the kernel's
// whole log and powers the VM off. The log states the VM's memory and the CPUs
// it brought up, which relay.log shows otherwise on few boots only: the kernel
// registers a virtio console, and starts to replay its log to it, before it
// can send on it, and what it writes until then is dropped (init_port_console
// and put_chars in Linux's drivers/char/virtio_console.c, hvc_console_print in
// drivers/tty/hvc/hvc_console.c). A macos-vz case (AGENTS.md) boots it with
// the driver.
//
// The one make relay-vm-reset builds resets the VM instead, in the way that
// the kernel says least of, and so in each boot, for the case that the driver
// ends a VM that boots again.
package main

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// reset, set at link time, makes the program reset the VM.
var reset string

func main() {
	if os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "relay-vm-size: runs as a Linux VM's first process only")
		os.Exit(2)
	}
	if reset != "" {
		fmt.Printf("relay-vm-size: resetting: %v\n", resetNow())
		sleep()
	}
	if err := printLog(); err != nil {
		fmt.Printf("relay-vm-size: %v\n", err)
	}
	// The console's queue is sent before the power goes; TCSBRK with 1 is
	// tcdrain.
	_ = unix.IoctlSetInt(int(os.Stdout.Fd()), unix.TCSBRK, 1)
	err := unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF)
	fmt.Printf("relay-vm-size: powering off: %v\n", err)
	sleep()
}

// sleep never returns: a first process that does panics the kernel, which
// would read as another fault.
func sleep() {
	for {
		time.Sleep(time.Hour)
	}
}

// resetNow resets the VM by the kernel's emergency restart, which announces no
// restart, and returns only if it cannot.
func resetNow() error {
	if err := os.MkdirAll("/proc", 0o555); err != nil {
		return err
	}
	if err := unix.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		return fmt.Errorf("mounting /proc: %w", err)
	}
	return os.WriteFile("/proc/sysrq-trigger", []byte("b"), 0)
}

func printLog() error {
	size, err := unix.Klogctl(unix.SYSLOG_ACTION_SIZE_BUFFER, nil)
	if err != nil {
		return fmt.Errorf("the size of the kernel's log: %w", err)
	}
	log := make([]byte, size)
	n, err := unix.Klogctl(unix.SYSLOG_ACTION_READ_ALL, log)
	if err != nil {
		return fmt.Errorf("the kernel's log: %w", err)
	}
	_, err = os.Stdout.Write(log[:n])
	return err
}
