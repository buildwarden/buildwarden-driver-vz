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
package main

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func main() {
	if os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "relay-vm-size: runs as a Linux VM's first process only")
		os.Exit(2)
	}
	if err := printLog(); err != nil {
		fmt.Printf("relay-vm-size: %v\n", err)
	}
	// The console's queue is sent before the power goes; TCSBRK with 1 is
	// tcdrain.
	_ = unix.IoctlSetInt(int(os.Stdout.Fd()), unix.TCSBRK, 1)
	err := unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF)
	fmt.Printf("relay-vm-size: powering off: %v\n", err)
	// A first process that returns panics the kernel, which would read as
	// another fault.
	for {
		time.Sleep(time.Hour)
	}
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
