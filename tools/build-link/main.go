//go:build darwin

// Command build-link is make build-link: the vz driver's proof of the build
// link (DRV-83, cases 1 to 4; docs/guide.md, "The build link"), run on an
// Apple Silicon Mac with the active prepared image, after make build, as
// the user builds run as (no root). It drives dist/warden with the driver
// beside it: build B holds the Mac's second macOS VM on its own /30 while
// build A probes everything it could address; then a kept build and a build
// after it. The Mac listens on one port of every address it holds, so that
// what reaches it is seen there.
//
// It prints one line per case and target, `<case id> <what> : <result>`,
// where the result is pass, fail: <what was seen>, relay-side: <what
// answered>, not run: <why> or not applicable: <why>, keeps the evidence
// under -out, and exits 0 when no line fails and every case ran, 1 when one
// fails, else 2 when one was not run; a refusal to start is exit 2 too.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

func main() {
	out := flag.String("out", "", "the evidence directory (default "+
		"dist/build-link/<UTC time>/)")
	flag.Parse()
	p, err := start(*out)
	if err != nil {
		fmt.Fprintf(os.Stderr, "build-link: %v\n", err)
		os.Exit(2)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		s := <-sig
		p.say("build-link: %v: stopping the builds it started", s)
		p.cleanup()
		os.Exit(2)
	}()
	p.run()
	p.cleanup()
	os.Exit(p.finish())
}

// prog is one run: its paths and what it found.
type prog struct {
	out, warden, probe string
	seq                int
	summary            io.Writer
	failed, notRun     bool
	lis                *listeners
	holder             *running
}

// start checks that the run can start and makes its evidence directory.
func start(out string) (*prog, error) {
	if runtime.GOARCH != "arm64" {
		return nil, fmt.Errorf("%s", refusal)
	}
	if path, err := exec.LookPath("warden-driver-vz"); err == nil {
		return nil, fmt.Errorf("%s is on PATH, and warden would run it before "+
			"dist/'s: remove its directory from PATH", path)
	}
	p := &prog{}
	for name, path := range map[string]*string{"dist/warden": &p.warden,
		"dist/build-link-probe": &p.probe, "dist/warden-driver-vz": new(string)} {
		abs, err := filepath.Abs(name)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(abs); err != nil {
			return nil, fmt.Errorf("%s is missing: run make build, then make "+
				"build-link, in the repository", name)
		}
		*path = abs
	}
	if out == "" {
		now := time.Now().UTC().Format("20060102T150405Z")
		out = filepath.Join("dist", "build-link", now)
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return nil, err
	}
	p.out = abs
	if err := os.MkdirAll(p.out, 0o755); err != nil {
		return nil, err
	}
	f, err := os.Create(filepath.Join(p.out, "results.txt"))
	if err != nil {
		return nil, err
	}
	p.summary = io.MultiWriter(os.Stdout, f)
	return p, nil
}

// say prints a progress line to stderr.
func (p *prog) say(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

// print prints lines and keeps the run's verdict.
func (p *prog) print(lines ...line) {
	for _, l := range lines {
		switch l.result {
		case fail:
			p.failed = true
		case notRun:
			p.notRun = true
		}
		fmt.Fprintln(p.summary, l)
		for _, n := range l.notes {
			fmt.Fprintf(p.summary, "    %s\n", n)
		}
	}
}

// note writes a line of what the run found to the results, not a verdict.
func (p *prog) note(format string, args ...any) {
	fmt.Fprintf(p.summary, "# "+format+"\n", args...)
}

// cleanup stops the holder and the listeners, if they run.
func (p *prog) cleanup() {
	if p.holder != nil {
		p.holder.stop()
		p.holder = nil
	}
	if p.lis != nil {
		p.lis.close()
	}
}

func (p *prog) finish() int {
	p.say("build-link: evidence in %s", p.out)
	switch {
	case p.failed:
		return 1
	case p.notRun:
		return 2
	}
	return 0
}
