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

// Both ends of the socket pair are close-on-exec, so a child the driver
// starts after making the link (codesign, a go build of the relay) holds
// neither.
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

// The relay gets its end as fd 3 alone, never the build's; once it has
// started, the driver holds the relay's end no more, and still holds the
// build's.
func TestRelayHoldsItsEndAlone(t *testing.T) {
	vn := newNetwork(t)
	build, relay := inode(t, vn.BuildSocketFD), inode(t, vn.RelaySocketFD)
	cmd, out := child()
	if err := startWithRelayEnd(cmd, vn); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the child: %v", err)
	}
	held := childSockets(t, out.String())
	if fds := held[relay]; len(fds) != 1 || fds[0] != 3 {
		t.Errorf("the relay holds its end as fd %v, want [3]", fds)
	}
	if fds := held[build]; len(fds) > 0 {
		t.Errorf("the relay holds the build's end as fd %v", fds)
	}
	runtime.GC() // the relay end's file, had it not been closed, would be here
	for fd, ino := range sockets() {
		if ino == relay {
			t.Errorf("the driver still holds the relay's end as fd %d", fd)
		}
	}
	if vn.RelaySocketFD != -1 {
		t.Errorf("the network still names the relay's end, fd %d", vn.RelaySocketFD)
	}
	if got := inode(t, vn.BuildSocketFD); got != build {
		t.Errorf("the build's end is now inode %d, want %d", got, build)
	}
}

// The relay's end is taken once: Close then closes the build's end alone,
// once, however the taken file is closed and collected.
func TestTakeRelayEndOnce(t *testing.T) {
	vn := newNetwork(t)
	build := vn.BuildSocketFD
	f, err := vn.TakeRelayEnd()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vn.TakeRelayEnd(); err == nil {
		t.Error("the relay's end was taken twice")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f = nil
	runtime.GC()
	if _, err := unix.FcntlInt(uintptr(build), unix.F_GETFD, 0); err != nil {
		t.Fatalf("the build's end (fd %d) closed with the relay's: %v", build, err)
	}
	if err := vn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := vn.Close(); err != nil {
		t.Fatalf("a second Close: %v", err)
	}
}
