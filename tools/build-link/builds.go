//go:build darwin

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// script is every build's: warden-io, baked into the image, fetches the
// probe and its spec from the build's context, and the build runs it, then
// stays up for hold seconds, so that the Mac can be looked at while it
// runs.
const script = `#!/bin/sh
set -e
/usr/local/bin/warden-io fetch build-link-probe -o /tmp/build-link-probe
/usr/local/bin/warden-io fetch spec.json -o /tmp/build-link-spec.json
chmod 0755 /tmp/build-link-probe
/tmp/build-link-probe /tmp/build-link-spec.json
sleep %d
`

// running is a warden build started in the background.
type running struct {
	name, dir string // the build's evidence directory
	c         *exec.Cmd
	log       string
	done      chan struct{}
	code      int
}

// startBuild writes a build's context (the probe, its spec and its script)
// and starts `warden build --driver vz` of it with extra flags.
func (p *prog) startBuild(name string, spec report.Spec, hold int,
	extra ...string) (*running, error) {
	p.seq++
	dir := filepath.Join(p.out, fmt.Sprintf("%03d-%s", p.seq, name))
	ctx := filepath.Join(dir, "context")
	if err := os.MkdirAll(ctx, 0o755); err != nil {
		return nil, err
	}
	probe, err := os.ReadFile(p.probe)
	if err != nil {
		return nil, err
	}
	js, _ := json.MarshalIndent(spec, "", "  ")
	for f, b := range map[string][]byte{"build-link-probe": probe, "spec.json": js,
		"build.sh": []byte(fmt.Sprintf(script, hold))} {
		if err := os.WriteFile(filepath.Join(ctx, f), b, 0o755); err != nil {
			return nil, err
		}
	}
	args := append([]string{"build", "--driver", "vz", "--no-compress",
		"-o", filepath.Join(dir, "output"), "--script", filepath.Join(ctx, "build.sh")},
		extra...)
	args = append(args, ctx)
	r := &running{name: name, dir: dir, log: filepath.Join(dir, "warden.log"),
		done: make(chan struct{})}
	log, err := os.Create(r.log)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(log, "$ %s %s\n", p.warden, strings.Join(args, " "))
	r.c = exec.Command(p.warden, args...)
	r.c.Stdout, r.c.Stderr = log, log
	if err := r.c.Start(); err != nil {
		log.Close()
		return nil, err
	}
	go func() {
		err := r.c.Wait()
		r.code = 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			r.code = ee.ExitCode()
		} else if err != nil {
			r.code = -1
		}
		fmt.Fprintf(log, "exit %d\n", r.code)
		log.Close()
		close(r.done)
	}()
	return r, nil
}

// result waits until the build's probe has printed its result, the build
// has ended, or within has passed.
func (r *running) result(within time.Duration) (report.Result, bool) {
	deadline := time.After(within)
	for {
		if res, ok := r.probeResult(); ok {
			return res, true
		}
		select {
		case <-r.done:
			return r.probeResult()
		case <-deadline:
			return report.Result{}, false
		case <-time.After(2 * time.Second):
		}
	}
}

// wait waits for the build's end and returns its exit code.
func (r *running) wait() int {
	<-r.done
	return r.code
}

// refused is whether macOS refused to start the build's VM for its limit of
// macOS VMs (vmLimit).
func (r *running) refused() bool {
	if r == nil {
		return false
	}
	b, _ := os.ReadFile(r.log)
	return vmLimit(string(b))
}

// stop ends the build as Ctrl-C would and waits for it.
func (r *running) stop() {
	_ = r.c.Process.Signal(syscall.SIGINT)
	select {
	case <-r.done:
	case <-time.After(3 * time.Minute):
		_ = r.c.Process.Kill()
		<-r.done
	}
}

// probeResult is the probe's result, from warden's output, which echoes
// the guest's console, else from the console's own log.
func (r *running) probeResult() (report.Result, bool) {
	if res, ok := readResult(r.log); ok {
		return res, true
	}
	return readResult(filepath.Join(r.output(), "build-output.log"))
}

// output is the build's output directory.
func (r *running) output() string { return filepath.Join(r.dir, "output") }

func readResult(path string) (report.Result, bool) {
	var res report.Result
	f, err := os.Open(path)
	if err != nil {
		return res, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		if _, js, ok := strings.Cut(sc.Text(), report.Marker); ok {
			return res, json.Unmarshal([]byte(js), &res) == nil
		}
	}
	return res, false
}

// build runs one build to its end and returns the probe's result.
func (p *prog) build(name string, spec report.Spec, extra ...string) (report.Result,
	bool, *running) {
	r, err := p.startBuild(name, spec, 0, extra...)
	if err != nil {
		return report.Result{Err: err.Error()}, false, nil
	}
	r.wait()
	res, ok := r.probeResult()
	return res, ok, r
}

// relayLog is the build's relay.log, from its output directory.
func relayLog(r *running) string {
	var found string
	_ = filepath.Walk(r.output(), func(path string, info os.FileInfo, err error) error {
		if err == nil && found == "" && info.Name() == "relay.log" {
			found = path
		}
		return nil
	})
	b, _ := os.ReadFile(found)
	return string(b)
}

// inspect verifies a build's ledger with warden inspect --json and returns
// its JSON and whether the ledger is valid.
func (p *prog) inspect(name, dir string) (string, bool) {
	code, out := p.cmd(name, p.warden, "inspect", "--json", dir)
	var doc struct {
		Header struct {
			Valid bool `json:"valid"`
		} `json:"header"`
	}
	start := strings.Index(out, "{")
	if code != 0 || start < 0 || json.Unmarshal([]byte(out[start:]), &doc) != nil {
		return out, false
	}
	return out, doc.Header.Valid
}
