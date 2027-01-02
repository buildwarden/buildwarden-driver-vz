package vz

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/buildwarden/buildwarden/driver"
)

// secretMark stands for the claim token wherever the relay VM's console has it.
const secretMark = "<claim token>"

const (
	// consoleTail is how much of a console's end is kept for lastLines:
	// more than the trace a kernel prints after it says why it panicked.
	consoleTail = 8 << 10
	// consoleLines is how many lines lastLines gives.
	consoleLines = 5
)

const (
	// panicLine is in a panic's first line, which says why, and again in its
	// last, which a kernel that stays where it panicked writes after its trace
	// with its other CPUs stopped, so that nothing can write into it.
	panicLine = "Kernel panic - not syncing"
	// restartLine is in what a kernel writes just before it resets the machine
	// because its init asked for it.
	restartLine = "reboot: Restarting system"
)

// console takes what the relay VM writes to its console and passes it on with
// secret replaced: a kernel logs its command line, claim token included, among
// its first lines, which most boots lose before the console works and some do
// not (docs/guide.md, "The relay"). It keeps the end of it, for the message of
// a VM that stopped.
type console struct {
	mu     sync.Mutex
	outs   []io.Writer
	secret []byte
	// held is the end of the output that may be the start of a secret cut
	// between two writes.
	held []byte
	tail []byte
	// failed is set once an output could not be written, which is said once.
	failed bool
}

func newConsole(secret string, outs ...io.Writer) *console {
	return &console{secret: []byte(secret), outs: outs}
}

// Write never fails: an error here would end the reading of the console, and
// with it the driver's wait for the relay's start line, over a full disk.
func (c *console) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := append(c.held, p...)
	if len(c.secret) > 0 {
		b = bytes.ReplaceAll(b, c.secret, []byte(secretMark))
	}
	n := len(b) - c.cut(b)
	c.emit(b[:n])
	c.held = bytes.Clone(b[n:])
	return len(p), nil
}

// cut is the length of b's longest end that starts the secret.
func (c *console) cut(b []byte) int {
	for n := min(len(b), len(c.secret)-1); n > 0; n-- {
		if bytes.HasPrefix(c.secret, b[len(b)-n:]) {
			return n
		}
	}
	return 0
}

func (c *console) emit(b []byte) {
	if len(b) == 0 {
		return
	}
	for _, w := range c.outs {
		if _, err := w.Write(b); err != nil && !c.failed {
			c.failed = true
			fmt.Fprintf(os.Stderr, "[warden] warning: the relay VM's console is not "+
				"kept whole: %v\n", err)
		}
	}
	c.tail = append(c.tail, b...)
	if over := len(c.tail) - consoleTail; over > 0 {
		c.tail = bytes.Clone(c.tail[over:])
	}
}

// close ends the output. What is held then is part of the token, unless a
// console ended, with no newline, in the character the token starts with: it
// is not worth a leak to tell the two apart.
func (c *console) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.held) > 0 {
		c.emit([]byte(secretMark))
		c.held = nil
	}
}

// lastLines are the console's last lines, safe to print in one line. A kernel
// that panicked prints a trace after it says why, and one that restarted boots
// again, which would push the reason out, so the lines then end at that one.
func (c *console) lastLines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var lines []string
	for _, l := range strings.Split(string(c.tail), "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		lines = append(lines, driver.EscapeOutside(l))
		if strings.Contains(l, panicLine) || strings.Contains(l, restartLine) {
			break
		}
	}
	return lines[max(0, len(lines)-consoleLines):]
}
