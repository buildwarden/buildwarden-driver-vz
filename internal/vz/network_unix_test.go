//go:build unix

package vz

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/buildwarden/buildwarden/driver/buildlink"
)

// fdHelperEnv makes the test binary the child of the tests below: it prints
// each socket it holds, "<fd> <inode>", and exits.
const fdHelperEnv = "VZ_TEST_PRINT_SOCKETS"

// TestHelperPrintSockets is the child: not a test of its own.
func TestHelperPrintSockets(t *testing.T) {
	if os.Getenv(fdHelperEnv) != "1" {
		t.Skip("the child of the socket-pair tests")
	}
	for fd, ino := range sockets() {
		fmt.Printf("%d %d\n", fd, ino)
	}
	os.Exit(0)
}

// sockets maps each socket this process holds, by descriptor, to its inode,
// which names the socket whatever number a process holds it under.
func sockets() map[int]uint64 {
	held := map[int]uint64{}
	for fd := 0; fd < 1024; fd++ {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFSOCK {
			held[fd] = uint64(st.Ino)
		}
	}
	return held
}

func inode(t *testing.T, fd int) uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		t.Fatalf("fstat %d: %v", fd, err)
	}
	return uint64(st.Ino)
}

// child is the test binary as the child above, to be started.
func child() (*exec.Cmd, *bytes.Buffer) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperPrintSockets$")
	cmd.Env = append(os.Environ(), fdHelperEnv+"=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	return cmd, &out
}

// childSockets parses the child's output: inode -> the descriptors it
// holds it under.
func childSockets(t *testing.T, out string) map[uint64][]int {
	t.Helper()
	held := map[uint64][]int{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		fd, err1 := strconv.Atoi(f[0])
		ino, err2 := strconv.ParseUint(f[1], 10, 64)
		if err1 != nil || err2 != nil {
			t.Fatalf("the child printed %q", line)
		}
		held[ino] = append(held[ino], fd)
	}
	return held
}

func newNetwork(t *testing.T) *VirtualNetwork {
	t.Helper()
	vn, err := NewVirtualNetwork(buildlink.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vn.Close() })
	return vn
}

// Both ends of the socket pair are close-on-exec, so no child the driver
// starts holds either. Neither end is given to a process any more, as the
// relay's once was: both are Virtualization.framework's to use, so this is all
// that keeps a build's link to its own two VMs on the driver's side.
func TestSocketPairEndsAreCloseOnExec(t *testing.T) {
	vn := newNetwork(t)
	for name, fd := range map[string]int{"build": vn.BuildSocketFD,
		"relay": vn.RelaySocketFD} {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil {
			t.Fatal(err)
		}
		if flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("the %s end (fd %d) is not close-on-exec", name, fd)
		}
	}
	build, relay := inode(t, vn.BuildSocketFD), inode(t, vn.RelaySocketFD)
	cmd, out := child()
	if err := cmd.Run(); err != nil {
		t.Fatalf("the child: %v", err)
	}
	held := childSockets(t, out.String())
	if fds := held[build]; len(fds) > 0 {
		t.Errorf("a child holds the build's end as fd %v", fds)
	}
	if fds := held[relay]; len(fds) > 0 {
		t.Errorf("a child holds the relay's end as fd %v", fds)
	}
}

// Each end has the buffers a build at full speed needs: a frame that finds
// the other end's buffer full is lost.
func TestSocketPairBuffers(t *testing.T) {
	vn := newNetwork(t)
	for name, fd := range map[string]int{"build": vn.BuildSocketFD,
		"relay": vn.RelaySocketFD} {
		for opt, want := range map[int]int{unix.SO_SNDBUF: linkSendBuffer,
			unix.SO_RCVBUF: linkReceiveBuffer} {
			got, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, opt)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS == "linux" { // it reports twice what was asked for
				got /= 2
			}
			if got != want {
				t.Errorf("the %s end's option %d is %d, want %d", name, opt, got, want)
			}
		}
	}
}

// Close closes both ends, once.
func TestCloseBothEnds(t *testing.T) {
	vn := newNetwork(t)
	ends := map[string]int{"build": vn.BuildSocketFD, "relay": vn.RelaySocketFD}
	if err := vn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for name, fd := range ends {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
			t.Errorf("the %s end (fd %d) is open after Close", name, fd)
		}
	}
	if err := vn.Close(); err != nil {
		t.Fatalf("a second Close: %v", err)
	}
}
